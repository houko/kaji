//go:build !js

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/protocol"
)

// newStudioOrderCmd commissions a company cycle on a project in the running daemon, with the same settings the Studio screen offers.
func newStudioOrderCmd() *cobra.Command {
	var o protocol.StudioOrder
	var bot, project string
	var heads []string
	var unmanaged bool
	cmd := &cobra.Command{
		Use:   "order <brief...>",
		Short: "Queue a company cycle on a project in the running daemon",
		Long:  "Queue an eight-stage company cycle led by a general manager. Managed cycles need a Git project, a check command and a budget or turn ceiling. Nothing is published: releases stay local, external actions wait for you and a pull request opens only when you ask.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Brief = strings.Join(args, " ")
			o.Company, o.Enqueue, o.Room, o.Managed = true, true, "product", !unmanaged
			var err error
			if o.Heads, err = protocol.ParseStudioHeads(strings.Join(heads, ",")); err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.GetBot(ctx, bot)
				if err != nil {
					return err
				}
				o.BotID = b.ID
				if o.ProjectID, err = studioProject(ctx, cl, project); err != nil {
					return err
				}
				item, err := cl.StudioOrder(ctx, o)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() {
					fmt.Println(item.ID)
					if !cmdutil.FlagQuiet && item.Studio != nil {
						fmt.Printf("cycle %s queued, led by %s\n", item.Studio.Cycle, item.Studio.Lead)
					}
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&bot, "bot", "", "General manager (bot ID or handle)")
	f.StringVar(&project, "project", "", "Project ID (defaults to the project of the current workspace)")
	f.BoolVar(&unmanaged, "unmanaged", false, "Approve every stage yourself instead of the general manager")
	f.StringVar(&o.Objective, "objective", "", "Long-term objective that later rounds work toward")
	f.StringVar(&o.Criteria, "criteria", "", "Acceptance criteria")
	f.StringVar(&o.Check, "check", "", "Trusted shell command that verifies engineering, QA and release")
	f.Float64Var(&o.BudgetUSD, "budget", 0, "Round budget in USD")
	f.IntVar(&o.MaxTurns, "max-turns", 0, "Round turn ceiling including failures")
	f.IntVar(&o.Repairs, "repairs", 0, "Automatic repairs of a failed engineering check (default 1)")
	f.StringVar(&o.Signals, "signals", "", "Read-only shell command whose output the team and the strategy review read")
	f.IntVar(&o.AutoRounds, "auto-rounds", 0, "Follow-up rounds the general manager may start without you, each with the same budget")
	f.BoolVar(&o.AutoRelease, "auto-release", false, "Let the general manager accept a checked local release")
	f.IntVar(&o.WatchHours, "watch-hours", 0, "Re-read the signals of a settled project at this interval and plan a pre-approved round when they change")
	f.IntVar(&o.TurnMinutes, "turn-minutes", 0, "Timeout of one agent turn (managed default 30)")
	f.IntVar(&o.CheckMinutes, "check-minutes", 0, "Timeout of the check command and owner-run actions (default 20)")
	f.IntVar(&o.Seats, "seats", 3, "Specialists per stage")
	f.BoolVar(&o.RecruitHeads, "recruit-heads", false, "Hire a head for every department that has none")
	f.StringArrayVar(&heads, "head", nil, "Model of a recruited head as room=provider/model, for example engineering=codex/gpt-5.5 (repeatable)")
	f.BoolVar(&o.AutoResume, "auto-resume", true, "Resume a checked handoff after a daemon restart")
	_ = cmd.MarkFlagRequired("bot")
	return cmd
}

func studioProject(ctx context.Context, cl *client.Client, explicit string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit, nil
	}
	ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, "")
	if err != nil {
		return "", fmt.Errorf("%w, or pass --project", err)
	}
	if ws.ProjectID == "" {
		return "", fmt.Errorf("workspace %s has no project; pass --project", ws.ID)
	}
	return ws.ProjectID, nil
}

// newStudioListCmd lists Studio assignments, newest cycle first, so the owner can find what waits for them.
func newStudioListCmd() *cobra.Command {
	var all bool
	var cycle string
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List Studio assignments",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: all || cycle != ""})
				if err != nil {
					return err
				}
				var items []protocol.BotItem
				for _, it := range list {
					if it.Studio != nil && (cycle == "" || it.Studio.Cycle == cycle) {
						items = append(items, it)
					}
				}
				cmdutil.PrintOutput(items, func() {
					rows := make([][]string, 0, len(items))
					for _, it := range items {
						m := it.Studio
						stage := "-"
						if m.Cycle != "" {
							stage = fmt.Sprintf("%d/%d %s", m.Stage+1, len(protocol.StudioCycle), m.Room)
						}
						rows = append(rows, []string{it.ID, string(it.Status), m.Phase, stage, m.Lead, cmdutil.OrDash(m.Decision), cmdutil.FirstLine(it.Title)})
					}
					cmdutil.PrintTable([]string{"ID", "STATUS", "PHASE", "STAGE", "LEAD", "DECISION", "BRIEF"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include closed assignments")
	cmd.Flags().StringVar(&cycle, "cycle", "", "Only the stages of this cycle")
	return cmd
}

// newStudioControlCmd applies an owner decision to one assignment against its latest version.
func newStudioControlCmd() *cobra.Command {
	var req protocol.StudioControl
	cmd := &cobra.Command{
		Use:   "control <item-id> <action>",
		Short: "Apply an owner decision to a Studio assignment",
		Long:  "Actions: resume, resume-checkpoint, resume-review, recheck, stop, takeover, fund-next (with --budget or --max-turns), handoff (branch the signed-off result into its own checkout), open-pr (push that branch and open a draft pull request), run-action and dismiss-action (with --action-id).",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.ItemID, req.Action = args[0], args[1]
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
				if err != nil {
					return err
				}
				found := false
				for _, it := range list {
					if it.ID == req.ItemID && it.Studio != nil {
						req.UpdatedAt, found = it.UpdatedAt, true
					}
				}
				if !found {
					return fmt.Errorf("studio assignment not found: %s", req.ItemID)
				}
				item, err := cl.StudioControl(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() {
					m := item.Studio
					fmt.Printf("%s  %s  %s\n", item.ID, item.Status, m.Phase)
					if h := m.Handoff; h != nil && (req.Action == "handoff" || req.Action == "open-pr") {
						fmt.Printf("branch %s at %.12s\n", h.Branch, h.Commit)
						if h.ChangeRequest != "" {
							fmt.Println(h.ChangeRequest)
						}
					}
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.Float64Var(&req.BudgetUSD, "budget", 0, "Budget for fund-next, or a higher budget for resume")
	f.IntVar(&req.MaxTurns, "max-turns", 0, "Turn ceiling for fund-next, or a higher ceiling for resume")
	f.StringVar(&req.ActionID, "action-id", "", "Proposed action for run-action or dismiss-action")
	f.StringVar(&req.Check, "check", "", "Replacement check command for recheck")
	return cmd
}

// newStudioOperationsCmd prints the ledger and everything that waits for the owner.
func newStudioOperationsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "operations",
		Short: "Show Studio spending, limits and what needs attention",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				op, err := cl.StudioOperations(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(op, func() {
					today := op.Ledger.Days[op.Today]
					fmt.Printf("Today:  %d/%d turns\n", today, op.Limits.DailyTurns)
					fmt.Printf("Month:  $%.2f of $%.2f, %d turns\n", op.Ledger.Total.USD, op.Limits.MonthlyUSD, op.Ledger.Total.Turns)
					if len(op.Attention) == 0 {
						return
					}
					rows := make([][]string, 0, len(op.Attention))
					for _, f := range op.Attention {
						rows = append(rows, []string{f.ItemID, f.Kind, cmdutil.FirstLine(f.Title), cmdutil.FirstLine(f.Detail)})
					}
					fmt.Println()
					cmdutil.PrintTable([]string{"ITEM", "KIND", "TITLE", "DETAIL"}, rows)
				})
				return nil
			})
		},
	}
}
