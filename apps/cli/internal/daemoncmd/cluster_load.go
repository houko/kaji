//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newClusterLoadCmd shows how busy the hosts are that the daemon places new work on.
func newClusterLoadCmd() *cobra.Command {
	var watch bool
	cmd := &cobra.Command{
		Use:   "load",
		Short: "Show the live load of this host and the connected ones, and which gets new work",
		Long:  "Show the live load of this host and the connected ones against their caps, and which of them gets the next work that is placed automatically (kaji run --on auto) and why. FREE SLOTS is how many more sessions fit into what each computer has left now, whatever uses the rest: a session counts as one core, 2 GB of memory and 2 GB of disk unless placement.session_cores, placement.session_memory_gb and placement.session_disk_gb say otherwise. Each host keeps its own caps: set placement.max_sessions, placement.max_cpu_percent, placement.max_memory_percent or placement.min_free_disk_gb there with kaji daemon config set, or placement.disabled to keep automatic work off it. placement.labels describe the host to work that asks for a label (--node-selector), and placement.taints keep off work that does not tolerate them (--toleration). The table shows labels and taints once a host has some; every host also has the labels os and arch, which --json lists.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			if !cl.ServerInfo().Features.Placement {
				return fmt.Errorf("the daemon %s is too old for this; update it first", cl.ServerInfo().Version)
			}
			for {
				rctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
				st, err := cl.PlacementStatus(rctx)
				cancel()
				if ctx.Err() != nil {
					return nil
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() { printHostLoads(st) })
				if !watch {
					return nil
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(3 * time.Second):
				}
				if cmdutil.OutputFormat() == cmdutil.FormatTable {
					fmt.Println()
				}
			}
		},
	}
	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "Print the load again every 3 seconds until interrupted")
	return cmd
}

func printHostLoads(st protocol.PlacementStatus) {
	labeled, tainted := false, false
	for _, h := range st.Hosts {
		if h.Load != nil {
			labeled = labeled || ownLabels(h.Load.Caps.Labels) != ""
			tainted = tainted || len(h.Load.Caps.Taints) > 0
		}
	}
	head := []string{"HOST", "ID", "NEW WORK", "FREE SLOTS", "LOAD", "CPU / CAP", "MEMORY / CAP", "SESSIONS / CAP", "WORKERS", "QUEUED", "DISK FREE / MIN"}
	if labeled {
		head = append(head, "LABELS")
	}
	if tainted {
		head = append(head, "TAINTS")
	}
	rows := make([][]string, 0, len(st.Hosts))
	for _, h := range st.Hosts {
		state := "ready"
		if h.Next {
			state = "next"
		} else if h.Reason != "" {
			state = "no: " + protocol.PlacementReasonText(h.Reason, h.Load, protocol.HostRules{})
		}
		row := []string{cmp.Or(h.Name, h.ID), cmp.Or(h.ID, "-"), state, "-", "-", "-", "-", "-", "-", "-", "-"}
		if l := h.Load; l != nil {
			sessions := strconv.Itoa(l.Running)
			if l.Reserved > 0 {
				sessions += "+" + strconv.Itoa(l.Reserved)
			}
			slots := "-"
			if l.Slots != nil {
				slots = strconv.Itoa(*l.Slots)
			}
			row = append(row[:3], slots, percent(100*l.Score), capped(l.CPUPercent, l.Caps.MaxCPUPercent), capped(l.MemoryPercent, l.Caps.MaxMemoryPercent),
				sessions+" / "+strconv.Itoa(l.Caps.MaxSessions), strconv.Itoa(l.Workers), strconv.Itoa(l.Queued), "-")
			if l.DiskFree != nil {
				row[10] = fmt.Sprintf("%d GB / %d GB", *l.DiskFree>>30, l.Caps.MinFreeDiskGB)
			}
		}
		var caps protocol.PlacementConfig
		if h.Load != nil {
			caps = h.Load.Caps
		}
		if labeled {
			row = append(row, cmdutil.OrDash(ownLabels(caps.Labels)))
		}
		if tainted {
			row = append(row, cmdutil.OrDash(strings.Join(caps.Taints, ",")))
		}
		rows = append(rows, row)
	}
	running, slots, limit := protocol.PlacementCapacity(st.Hosts)
	fmt.Printf("%d running, %d can start now (at most %d if every host were idle)\n\n", running, slots, limit)
	cmdutil.PrintTable(head, rows)
	if st.Why != "" {
		fmt.Println("\nNext:", st.Why)
	}
	if l := st.Last; l != nil {
		fmt.Printf("Last placed %s on %s: %s\n", l.At.Local().Format(time.DateTime), l.Host, l.Why)
	}
}

// ownLabels writes the labels a host has besides the two that every host has.
func ownLabels(labels map[string]string) string {
	own := maps.Clone(labels)
	delete(own, protocol.HostLabelOS)
	delete(own, protocol.HostLabelArch)
	return protocol.FormatHostLabels(own)
}

func percent(v float64) string { return strconv.Itoa(int(v+.5)) + "%" }

func capped(v *float64, limit int) string {
	if v == nil {
		return "-"
	}
	return percent(*v) + " / " + strconv.Itoa(limit) + "%"
}
