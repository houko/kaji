//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newLimitsCmd shows or changes a session's own turn limits, cost cap and budget; without flags it shows them.
func newLimitsCmd() *cobra.Command {
	var (
		turnMinutes               int
		turnCost, maxCost         float64
		budgetTurns, budgetTokens int
		budgetCost                float64
		inherit                   bool
	)
	cmd := &cobra.Command{
		Use:   "limits <session-id>",
		Short: "Show or set a session's turn time and cost limits, total cost cap and budget (0 turns a limit off for the session)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			flags := cmd.Flags()
			req := protocol.SessionLimitsSetRequest{SessionID: a.ID, Inherit: inherit}
			if flags.Changed("turn-minutes") {
				req.TurnMaxMinutes = &turnMinutes
			}
			if flags.Changed("turn-cost") {
				req.TurnMaxCostUSD = &turnCost
			}
			if flags.Changed("max-cost") {
				req.MaxCostUSD = &maxCost
			}
			if flags.Changed("budget-turns") || flags.Changed("budget-tokens") || flags.Changed("budget-cost") {
				b := protocol.ChildBudget{}
				if a.Limits != nil && a.Limits.Budget != nil {
					b = *a.Limits.Budget
				}
				if flags.Changed("budget-turns") {
					b.Turns = budgetTurns
				}
				if flags.Changed("budget-tokens") {
					b.Tokens = budgetTokens
				}
				if flags.Changed("budget-cost") {
					b.CostUSD = budgetCost
				}
				req.Budget = &b
			}
			if inherit || req.TurnMaxMinutes != nil || req.TurnMaxCostUSD != nil || req.MaxCostUSD != nil || req.Budget != nil {
				if a, err = cl.SetSessionLimits(ctx, req); err != nil {
					return err
				}
			}
			cmdutil.PrintOutput(limitsOutput(a), func() { printLimits(a) })
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&turnMinutes, "turn-minutes", 0, "Stop each turn after this many minutes")
	f.Float64Var(&turnCost, "turn-cost", 0, "Stop each turn once it cost this many USD")
	f.Float64Var(&maxCost, "max-cost", 0, "Hold the session once its total cost reaches this many USD")
	f.IntVar(&budgetTurns, "budget-turns", 0, "Turns the session may take in total")
	f.IntVar(&budgetTokens, "budget-tokens", 0, "Input and output tokens the session may use in total")
	f.Float64Var(&budgetCost, "budget-cost", 0, "Cost in USD the session's budget allows")
	f.BoolVar(&inherit, "inherit", false, "Drop the session's own time and cost limits so the daemon's apply")
	return cmd
}

func limitsOutput(a protocol.SessionSnapshot) map[string]any {
	out := map[string]any{"sessionId": a.ID}
	if a.Limits != nil {
		out["limits"] = a.Limits
	}
	return out
}

// printLimits prints the session's own limits; a limit it does not override follows the daemon's settings.
func printLimits(a protocol.SessionSnapshot) {
	l := a.Limits
	if l == nil {
		l = &protocol.SessionLimits{}
	}
	usd := func(v *float64) string {
		if v == nil {
			return "daemon default"
		}
		if *v == 0 {
			return "off"
		}
		return fmt.Sprintf("$%.2f", *v)
	}
	minutes := "daemon default"
	if l.TurnMaxMinutes != nil {
		minutes = "off"
		if *l.TurnMaxMinutes > 0 {
			minutes = strconv.Itoa(*l.TurnMaxMinutes) + " min"
		}
	}
	fmt.Printf("%s\n  turn time limit: %s\n  turn cost limit: %s\n  total cost cap:  %s (used $%.2f)\n", a.ID, minutes, usd(l.TurnMaxCostUSD), usd(l.MaxCostUSD), l.CostUsedUSD)
	if b := l.Budget; b != nil {
		fmt.Printf("  budget:          %d/%d turns, %d/%d tokens, $%.2f/$%.2f\n", b.TurnsUsed, b.Turns, b.TokensUsed, b.Tokens, b.CostUsedUSD, b.CostUSD)
	}
	if l.Stop != nil {
		fmt.Printf("  stopped:         %s\n", l.Stop.Text())
	}
}
