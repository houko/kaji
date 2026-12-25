//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"fmt"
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
		Long:  "Show the live load of this host and the connected ones against their caps, and which of them gets the next work that is placed automatically (kaji run --on auto). Each host keeps its own caps: set placement.max_sessions, placement.max_cpu_percent, placement.max_memory_percent or placement.min_free_disk_gb there with kaji daemon config set, or placement.disabled to keep automatic work off it.",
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
	rows := make([][]string, 0, len(st.Hosts))
	for _, h := range st.Hosts {
		state := "ready"
		if h.Next {
			state = "next"
		} else if h.Reason != "" {
			state = "no: " + strings.ReplaceAll(h.Reason, "_", " ")
		}
		row := []string{cmp.Or(h.Name, h.ID), cmp.Or(h.ID, "-"), state, "-", "-", "-", "-", "-", "-", "-"}
		if l := h.Load; l != nil {
			sessions := strconv.Itoa(l.Running)
			if l.Reserved > 0 {
				sessions += "+" + strconv.Itoa(l.Reserved)
			}
			row = append(row[:3], percent(100*l.Score), capped(l.CPUPercent, l.Caps.MaxCPUPercent), capped(l.MemoryPercent, l.Caps.MaxMemoryPercent),
				sessions+" / "+strconv.Itoa(l.Caps.MaxSessions), strconv.Itoa(l.Workers), strconv.Itoa(l.Queued), "-")
			if l.DiskFree != nil {
				row[9] = fmt.Sprintf("%d GB / %d GB", *l.DiskFree>>30, l.Caps.MinFreeDiskGB)
			}
		}
		rows = append(rows, row)
	}
	cmdutil.PrintTable([]string{"HOST", "ID", "NEW WORK", "LOAD", "CPU / CAP", "MEMORY / CAP", "SESSIONS / CAP", "WORKERS", "QUEUED", "DISK FREE / MIN"}, rows)
}

func percent(v float64) string { return strconv.Itoa(int(v+.5)) + "%" }

func capped(v *float64, limit int) string {
	if v == nil {
		return "-"
	}
	return percent(*v) + " / " + strconv.Itoa(limit) + "%"
}
