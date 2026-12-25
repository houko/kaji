//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewMachineCmd shows the daemon's computer: its load, what Kaji's sessions, terminals and scripts use of it, and its listening ports.
func NewMachineCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "machine", Short: "Show the daemon's computer, what Kaji's work uses of it, and end what uses too much"}
	cmd.AddCommand(newMachineStatusCmd(), newMachineUsageCmd(), newMachineEndCmd(), newMachinePortsCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func printMachine(m protocol.MachineStatus) {
	cpu := fmt.Sprintf("%d cores", m.Cores)
	if m.CPUBusyPercent != nil {
		cpu += fmt.Sprintf(", %.0f%% busy", *m.CPUBusyPercent)
	}
	if m.Load1 != nil {
		cpu += fmt.Sprintf(", load %.2f", *m.Load1)
	}
	fmt.Printf("cpu:      %s\n", cpu)
	if m.MemoryTotal != nil && m.MemoryAvailable != nil {
		fmt.Printf("memory:   %s available of %s\n", protocol.FormatBytes(*m.MemoryAvailable), protocol.FormatBytes(*m.MemoryTotal))
	}
	for _, d := range m.Disks {
		fmt.Printf("disk:     %s free of %s  %s (%s)\n", protocol.FormatBytes(d.Free), protocol.FormatBytes(d.Total), d.Path, d.Role)
	}
	if m.OnBattery != nil {
		power := "mains"
		if *m.OnBattery {
			power = "battery"
		}
		fmt.Printf("power:    %s\n", power)
	}
	if m.IdleSeconds != nil {
		fmt.Printf("last use: %s ago\n", time.Duration(*m.IdleSeconds)*time.Second)
	}
	fmt.Printf("sessions:   %d running\n", m.RunningSessions)
}

func newMachineStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show processor, memory, disks, power and running sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				m, err := cl.MachineStatus(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(m, func() { printMachine(m) })
				return nil
			})
		},
	}
}

func newMachineUsageCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "usage",
		Short: "List the memory and CPU of each session, terminal and script, and warn when the computer runs short",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ResourcesSnapshot(ctx)
				if err != nil {
					return err
				}
				ids := make([]string, len(snap.Usage))
				for i, u := range snap.Usage {
					ids[i] = u.ID
				}
				cmdutil.PrintOutputIDs(snap, ids, func() {
					if p := snap.Pressure; p != nil {
						fmt.Printf("%s pressure on %s since %s\n", p.Severity, p.Kind, p.Since.Local().Format(time.TimeOnly))
					}
					rows := make([][]string, len(snap.Usage))
					for i, u := range snap.Usage {
						rows[i] = []string{u.Kind, u.ID, cmdutil.OrDash(resourcePlace(u)), protocol.FormatBytes(u.MemoryBytes), fmt.Sprintf("%.0f%%", u.CPUPercent), fmt.Sprint(u.Processes), fmt.Sprint(u.PID), cmdutil.OneLine(u.Name, 40)}
					}
					cmdutil.PrintTable([]string{"KIND", "ID", "WORKSPACE", "MEMORY", "CPU", "PROCESSES", "PID", "NAME"}, rows)
				})
				return nil
			})
		},
	}
}

// resourcePlace names where a resource runs: its workspace, or its directory when a script runs in one that is no workspace.
func resourcePlace(u protocol.ResourceUsage) string {
	if u.WorkspaceID == "" && u.Kind == protocol.ResourceKindScript {
		return u.Cwd
	}
	return u.WorkspaceID
}

func newMachineEndCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "end <session|terminal|script> <id>",
		Short: "End the processes of a session, terminal or script listed by kaji machine usage",
		Long:  "End the processes of a session, terminal or script. A session stays and starts its processes again with its next message; a terminal is closed and a script is stopped.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, id := args[0], args[1]
			switch kind {
			case protocol.ResourceKindSession, protocol.ResourceKindTerminal, protocol.ResourceKindScript:
			default:
				return fmt.Errorf("cannot end a %q, only a session, terminal or script", kind)
			}
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ResourcesSnapshot(ctx)
				if err != nil {
					return err
				}
				var found []protocol.ResourceUsage
				var owners []string
				for _, u := range snap.Usage {
					if u.Kind == kind && u.ID == id && (workspaceID == "" || resourcePlace(u) == workspaceID) {
						found = append(found, u)
						owners = append(owners, cmdutil.OrDash(resourcePlace(u)))
					}
				}
				switch len(found) {
				case 0:
					return fmt.Errorf("%s %s runs no process", kind, id)
				case 1:
				default:
					return fmt.Errorf("%s %s runs in several workspaces, choose one with --workspace: %s", kind, id, strings.Join(owners, ", "))
				}
				u := found[0]
				if err := cl.EndResource(ctx, u); err != nil {
					return err
				}
				cmdutil.PrintDone("ended", u.ID, fmt.Sprintf("Ended %s %s (%s, pid %d)", u.Kind, u.ID, u.Name, u.PID))
				return nil
			})
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &workspaceID, "workspace", "Workspace of the script, or its directory when that is no workspace, when several run one with this ID")
	return cmd
}

func newMachinePortsCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "ports",
		Short: "List the TCP ports programs listen on, with the workspace each belongs to",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				if workspaceID != "" {
					if _, err := cmdutil.FindWorkspace(ctx, cl, workspaceID); err != nil {
						return err
					}
				}
				all, err := cl.ListListeningPorts(ctx, workspaceID, "")
				if err != nil {
					return err
				}
				list := make([]protocol.ListeningPort, 0, len(all))
				for _, p := range all {
					if workspaceID == "" || p.WorkspaceID == workspaceID {
						list = append(list, p)
					}
				}
				ports := make([]string, len(list))
				for i, p := range list {
					ports[i] = fmt.Sprint(p.Port)
				}
				cmdutil.PrintOutputIDs(list, ports, func() {
					rows := make([][]string, len(list))
					for i, p := range list {
						rows[i] = []string{fmt.Sprint(p.Port), p.Address, fmt.Sprint(p.PID), p.Process, cmdutil.OrDash(p.WorkspaceID), cmdutil.OrDash(p.Cwd)}
					}
					cmdutil.PrintTable([]string{"PORT", "ADDRESS", "PID", "PROCESS", "WORKSPACE", "DIRECTORY"}, rows)
				})
				return nil
			})
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &workspaceID, "workspace", "Only the ports of this workspace's programs")
	return cmd
}
