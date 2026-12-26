//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewUsageCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show provider quota, token, and spend usage across all sources",
		Long:  "Show provider quota, token, and spend usage across all sources, with each limit's own share and reset time below its provider. When a reading failed, the reason is shown, and the time of the last good one if its limits still apply.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			snaps, err := cl.UsageSnapshot(ctx, refresh)
			if err != nil {
				return err
			}
			providers := make([]string, len(snaps))
			for i, u := range snaps {
				providers[i] = u.Provider
			}
			cmdutil.PrintOutputIDs(snaps, providers, func() { writeUsage(os.Stdout, snaps, time.Now()) })
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Bypass cache and fetch fresh usage")
	cmdutil.AddOnFlag(cmd)
	cmd.AddCommand(newUsageHistoryCmd())
	return cmd
}

func writeUsage(w io.Writer, snaps []protocol.UsageSnapshot, now time.Time) {
	for _, u := range snaps {
		fmt.Fprintf(w, "%-14s %-11s %5.1f%%  $%.4f  sessions=%d  %s\n", u.Label, u.Status, u.UsedPercent, u.CostUSD, u.Sessions, u.Plan)
		kept := false
		for _, m := range u.Metrics {
			if !isUsageWindow(m) {
				continue
			}
			kept = kept || m.ResetAt != ""
			share, reset := usageReset(m, now)
			fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %-24s %6s  %s", m.Label, share, reset), " "))
		}
		if u.Error == "" {
			continue
		}
		reason := cmdutil.OneLine(u.Error, 200)
		switch at := u.FetchedAt.Local().Format("2006-01-02 15:04"); {
		case u.Status != "error":
			fmt.Fprintf(w, "  %s\n", reason)
		case kept:
			// The daemon keeps the windows of the last good reading, and its time, past a failed one.
			fmt.Fprintf(w, "  reading failed: %s; the limits above were read at %s\n", reason, at)
		default:
			fmt.Fprintf(w, "  reading failed at %s: %s\n", at, reason)
		}
	}
}

// isUsageWindow tells a limit with a used share from a counter, such as tokens, and a balance.
func isUsageWindow(m protocol.UsageMetric) bool {
	return m.Unit == "" || m.UsedPercent > 0 || m.ResetAt != "" || m.DurationSeconds > 0
}

// usageReset is a window's used share and when it resets. A share read before the window reset says nothing any more.
func usageReset(m protocol.UsageMetric, now time.Time) (share, reset string) {
	share = fmt.Sprintf("%.1f%%", m.UsedPercent)
	if m.ResetAt == "" {
		return share, ""
	}
	at, err := time.Parse(time.RFC3339, m.ResetAt)
	if err != nil {
		return share, "resets " + m.ResetAt
	}
	local := at.Local().Format("2006-01-02 15:04")
	if !at.After(now) {
		return "-", "reset at " + local
	}
	return share, fmt.Sprintf("resets in %s (%s)", timeLeft(at.Sub(now)), local)
}

// timeLeft writes a positive duration in its two largest units, rounded up to the minute.
func timeLeft(d time.Duration) string {
	mins := int(math.Ceil(d.Minutes()))
	switch days, hours, minutes := mins/(24*60), mins/60%24, mins%60; {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}
