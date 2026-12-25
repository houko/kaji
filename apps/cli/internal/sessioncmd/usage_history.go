//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// usageHistoryKeys name the groups of kaji usage history --by.
var usageHistoryKeys = map[string]func(protocol.UsageHistoryRow) string{
	"day":      func(r protocol.UsageHistoryRow) string { return r.Start.Local().Format(time.DateOnly) },
	"provider": func(r protocol.UsageHistoryRow) string { return r.Provider },
	"model":    func(r protocol.UsageHistoryRow) string { return r.Provider + "/" + cmp.Or(r.Model, "default") },
	"project":  func(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID, "-") },
}

func newUsageHistoryCmd() *cobra.Command {
	var days int
	var by string
	cmd := &cobra.Command{
		Use:   "history",
		Short: "Show the tokens and spend of past turns by day, provider, model or project",
		Long:  "Show the tokens and spend of the turns that ended in the last days, today included, by day, provider, model or project. Input leaves out what the model read from its cache, which has a column of its own. Deleted sessions stay counted.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			key := usageHistoryKeys[by]
			if key == nil {
				return fmt.Errorf("--by takes day, provider, model or project, not %q", by)
			}
			if days < 1 || days > protocol.MaxUsageHistoryPeriods {
				return fmt.Errorf("--days takes 1 to %d", protocol.MaxUsageHistoryPeriods)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			history, err := cl.UsageHistory(ctx, protocol.UsageHistoryDays(time.Now(), days))
			if err != nil {
				return err
			}
			rows := history.Totals(key)
			if by != "day" {
				protocol.SortUsageTotals(rows)
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.Key
			}
			cmdutil.PrintOutputIDs(rows, ids, func() { writeUsageHistory(os.Stdout, rows, by, history.Since) })
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 30, "Number of days, today included")
	cmd.Flags().StringVar(&by, "by", "day", "Group by day, provider, model or project")
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func writeUsageHistory(w io.Writer, groups []protocol.UsageTotal, by string, since *time.Time) {
	if since == nil {
		fmt.Fprintln(w, "No turn has been recorded yet.")
		return
	}
	if len(groups) == 0 {
		fmt.Fprintln(w, "No turn ended in these days.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintf(tw, "%s\tTURNS\tINPUT\tCACHED\tOUTPUT\tCOST\t\n", strings.ToUpper(by))
	total := protocol.UsageTotal{Key: "total"}
	line := func(g protocol.UsageTotal) {
		cost := "-"
		if g.CostUSD > 0 {
			cost = fmt.Sprintf("$%.2f", g.CostUSD)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\t\n", g.Key, g.Turns, g.InputTokens, g.CachedInputTokens, g.OutputTokens, cost)
	}
	for _, g := range groups {
		line(g)
		total.Turns += g.Turns
		total.InputTokens += g.InputTokens
		total.CachedInputTokens += g.CachedInputTokens
		total.OutputTokens += g.OutputTokens
		total.CostUSD += g.CostUSD
	}
	line(total)
	_ = tw.Flush()
	fmt.Fprintf(w, "Recorded since %s.\n", since.Local().Format(time.DateOnly))
}
