package daemoncmd

import (
	"cmp"
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newHostStatusCmd shows what the daemon's control center knows.
func newHostStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the agents and load of this daemon and every connected host",
		Long:  "Show the state of every agent on this daemon and its connected hosts, as its control center merges them. A host that is offline shows its last known state. With --json, sequence is that of the last webhook event the state includes.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.ControlStatus(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() { printControlStatus(st) })
				return nil
			})
		},
	}
}

func printControlStatus(st protocol.ControlStatus) {
	var hosts, agents [][]string
	for _, h := range st.Hosts {
		status, load := "online", protocol.PressureNone
		if !h.Online {
			status = "offline"
		}
		if h.Load != nil {
			load = h.Load.Level
			if h.Load.Pressure != nil {
				load += " (" + h.Load.Pressure.Kind + ")"
			}
		}
		hosts = append(hosts, []string{h.Name, status, load, fmt.Sprint(len(h.Agents)), h.Error})
		for _, a := range h.Agents {
			agents = append(agents, []string{h.Name, a.ID, a.State, a.Provider, cmp.Or(a.ParentAgentID, "-"), cmdutil.OneLine(a.Title, 50)})
		}
	}
	cmdutil.PrintTable([]string{"HOST", "STATUS", "PRESSURE", "AGENTS", "ERROR"}, hosts)
	if len(agents) > 0 {
		fmt.Println()
		cmdutil.PrintTable([]string{"HOST", "AGENT ID", "STATE", "PROVIDER", "PARENT", "TITLE"}, agents)
	}
}
