//go:build !js

package agentcmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newAgentGoalCmd groups the goal mode commands: show, set an objective an agent keeps working toward, pause, resume or clear it.
func newAgentGoalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "goal", Short: "Keep an agent working toward an objective until it is verifiably done"}
	cmd.AddCommand(newGoalShowCmd(), newGoalSetCmd(), newGoalPausedCmd("pause", true), newGoalPausedCmd("resume", false), newGoalClearCmd())
	return cmd
}

func newGoalShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <agent-id>",
		Short: "Show an agent's goal and how far it has come",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, agentID string) (protocol.AgentSnapshot, error) {
				return cl.GetAgent(ctx, agentID)
			})
		},
	}
}

func newGoalSetCmd() *cobra.Command {
	var maxTurns, budgetTokens, noProgress int
	cmd := &cobra.Command{
		Use:   "set <agent-id> <objective>",
		Short: "Set or replace an agent's goal and start working on it",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, agentID string) (protocol.AgentSnapshot, error) {
				return cl.SetAgentGoal(ctx, protocol.AgentGoalSetRequest{
					AgentID:         agentID,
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
		Use:   use + " <agent-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, agentID string) (protocol.AgentSnapshot, error) {
				return cl.UpdateAgentGoal(ctx, protocol.AgentGoalUpdateRequest{AgentID: agentID, Paused: &paused})
			})
		},
	}
}

func newGoalClearCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "clear <agent-id>",
		Short: "Remove an agent's goal and stop its running goal turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, agentID string) (protocol.AgentSnapshot, error) {
				return cl.ClearAgentGoal(ctx, agentID)
			})
		},
	}
}

// goalLabel is a goal in one line: its status, the turns it took so far and the objective; "" without a goal.
func goalLabel(g *protocol.AgentGoal) string {
	if g == nil {
		return ""
	}
	turns := fmt.Sprint(g.Turns)
	if g.MaxTurns > 0 {
		turns += fmt.Sprintf("/%d", g.MaxTurns)
	}
	return fmt.Sprintf("%s (turn %s): %s", g.Status, turns, g.Objective)
}

// runGoalCmd resolves the agent, applies one goal request and prints the goal it leaves.
func runGoalCmd(ref string, apply func(ctx context.Context, cl *client.Client, agentID string) (protocol.AgentSnapshot, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	a, err := cmdutil.ResolveAgent(ctx, cl, ref)
	if err != nil {
		return err
	}
	a, err = apply(ctx, cl, a.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"agentId": a.ID, "goal": a.Goal}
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
