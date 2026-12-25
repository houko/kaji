//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionGoalCmd groups the goal mode commands: show, set an objective a session keeps working toward, pause, resume or clear it.
func newSessionGoalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "goal", Short: "Keep a session working toward an objective until it is verifiably done"}
	cmd.AddCommand(newGoalShowCmd(), newGoalSetCmd(), newGoalPausedCmd("pause", true), newGoalPausedCmd("resume", false), newGoalClearCmd())
	return cmd
}

func newGoalShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <session-id>",
		Short: "Show a session's goal and how far it has come",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.GetSession(ctx, sessionID)
			})
		},
	}
}

func newGoalSetCmd() *cobra.Command {
	var maxTurns, budgetTokens, noProgress int
	cmd := &cobra.Command{
		Use:   "set <session-id> <objective>",
		Short: "Set or replace a session's goal and start working on it",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{
					SessionID:       sessionID,
					Objective:       strings.Join(args[1:], " "),
					MaxTurns:        maxTurns,
					BudgetTokens:    budgetTokens,
					NoProgressLimit: noProgress,
				})
			})
		},
	}
	cmd.Flags().IntVar(&maxTurns, "max-turns", 0, "Stop after this many goal turns (0: no limit)")
	cmd.Flags().IntVar(&budgetTokens, "budget-tokens", 0, "Stop once the goal turns used this many input and output tokens (0: no limit)")
	cmd.Flags().IntVar(&noProgress, "no-progress-limit", 0, "Pause after this many consecutive goal turns without a tool call or verdict (0: no limit)")
	return cmd
}

func newGoalPausedCmd(use string, paused bool) *cobra.Command {
	short := "Stop sending goal turns after the current one"
	if !paused {
		short = "Continue a paused, blocked or limited goal"
	}
	return &cobra.Command{
		Use:   use + " <session-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.UpdateSessionGoal(ctx, protocol.SessionGoalUpdateRequest{SessionID: sessionID, Paused: &paused})
			})
		},
	}
}

func newGoalClearCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "clear <session-id>",
		Short: "Remove a session's goal and stop its running goal turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.ClearSessionGoal(ctx, sessionID)
			})
		},
	}
}

// goalLabel is a goal in one line: its status, the turns it took so far and the objective; "" without a goal.
func goalLabel(g *protocol.SessionGoal) string {
	if g == nil {
		return ""
	}
	turns := fmt.Sprint(g.Turns)
	if g.MaxTurns > 0 {
		turns += fmt.Sprintf("/%d", g.MaxTurns)
	}
	return fmt.Sprintf("%s (turn %s): %s", g.Status, turns, g.Objective)
}

// runGoalCmd resolves the session, applies one goal request and prints the goal it leaves.
func runGoalCmd(ref string, apply func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	a, err := cmdutil.ResolveSession(ctx, cl, ref)
	if err != nil {
		return err
	}
	a, err = apply(ctx, cl, a.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"sessionId": a.ID, "goal": a.Goal}
	cmdutil.PrintOutput(out, func() {
		g := a.Goal
		if g == nil {
			fmt.Printf("%s has no goal\n", a.ID)
			return
		}
		fmt.Printf("%s goal %s\n", a.ID, goalLabel(g))
		if g.LastReason != "" {
			fmt.Printf("  %s\n", g.LastReason)
		}
	})
	return nil
}
