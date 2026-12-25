//go:build !js

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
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
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.GetBot(ctx, bot)
				if err != nil {
					return err
				}
				o.BotID = b.ID
				if o.ProjectID, err = studioProject(ctx, cl, project); err != nil {
					return err
				}
				for room, head := range o.Heads {
					head.Provider = strings.ToLower(head.Provider)
					if err := cmdutil.CheckProviderAndModel(ctx, cl, head.Provider, head.Model, ""); err != nil {
						return err
					}
					o.Heads[room] = head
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
	f.StringVar(&project, "project", "", "Project ID, name or directory (defaults to the project of the current workspace)")
	f.BoolVar(&unmanaged, "unmanaged", false, "Approve every stage yourself instead of the general manager")
	f.StringVar(&o.Objective, "objective", "", "Long-term objective that later rounds work toward")
	f.StringVar(&o.Criteria, "criteria", "", "Acceptance criteria")
	f.StringVar(&o.QualityCheck, "quality-check", "", "Trusted playtest writing report.json (playtest string, frames array of 2-4 PNG filenames) in $KAJI_REVIEW_DIR for three independent reviews")
	f.StringVar(&o.DesignCheck, "design-check", "", "Trusted shell command that verifies design files before engineering")
	f.StringVar(&o.Check, "check", "", "Trusted shell command that verifies engineering, QA and release")
	f.Float64Var(&o.BudgetUSD, "budget", 0, "Round budget in USD")
	f.IntVar(&o.MaxTurns, "max-turns", 0, "Round turn ceiling including failures")
	f.IntVar(&o.Repairs, "repairs", 0, "Automatic repairs of a failed design or engineering check (default: the company repairs from kaji studio profile)")
	f.StringVar(&o.Signals, "signals", "", "Read-only shell command whose output the team and the strategy review read")
	f.IntVar(&o.AutoRounds, "auto-rounds", 0, "Follow-up rounds the general manager may start without you, each with the same budget")
	f.BoolVar(&o.AutoRelease, "auto-release", false, "Let the general manager accept a checked local release")
	f.IntVar(&o.WatchHours, "watch-hours", 0, "Re-read the signals of a settled project at this interval and plan a pre-approved round when they change")
	f.IntVar(&o.TurnMinutes, "turn-minutes", 0, "Timeout of one session turn (default: the managed-turn timeout from kaji studio profile; unmanaged turns have no limit)")
	f.IntVar(&o.CheckMinutes, "check-minutes", 0, "Timeout of the check command and owner-run actions (default: the company check timeout from kaji studio profile)")
	f.IntVar(&o.Seats, "seats", 0, "Specialists per stage (default: the company team size from kaji studio profile)")
	f.BoolVar(&o.RecruitHeads, "recruit-heads", false, "Hire a head for every department that has none")
	f.StringArrayVar(&heads, "head", nil, "Model of a recruited head as room=provider/model, for example engineering=codex/gpt-6.3-astra (repeatable)")
	f.BoolVar(&o.AutoResume, "auto-resume", true, "Resume a checked handoff after a daemon restart")
	_ = cmd.MarkFlagRequired("bot")
	return cmd
}

func studioProject(ctx context.Context, cl *client.Client, explicit string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		projects, err := cl.ListProjects(ctx)
		if err != nil {
			return "", err
		}
		return matchProject(projects, explicit)
	}
	return cmdutil.CurrentProjectID(ctx, cl)
}

// matchProject finds a project by ID, directory or name.
func matchProject(projects []protocol.Project, ref string) (string, error) {
	dir := ref
	if abs, err := filepath.Abs(ref); err == nil {
		dir = abs
	}
	var named []string
	for _, p := range projects {
		if p.ID == ref || p.Path == dir || p.Path == ref {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, ref) {
			named = append(named, p.ID)
		}
	}
	switch len(named) {
	case 0:
		return "", fmt.Errorf("project not found: %s (see kaji project ls)", ref)
	case 1:
		return named[0], nil
	}
	return "", fmt.Errorf("several projects are called %s, use an ID: %s", ref, strings.Join(named, ", "))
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
						rows = append(rows, []string{it.ID, string(it.Status), m.Phase, studioStage(m), m.Lead, cmdutil.OrDash(m.Decision), cmdutil.FirstLine(it.Title)})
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

// studioActions are the owner decisions the daemon accepts. The daemon answers an unknown one with whatever the assignment's state rejects first.
var studioActions = []string{
	"resume", "resume-checkpoint", "resume-review", "recheck", "stop",
	"note", "hold", "unhold", "expedite", "defer", "cancel-queued",
	"takeover", "fund-next", "handoff", "open-pr", "restore-start", "restore-result",
	"run-action", "dismiss-action",
	"reinforce", "transfer", "replace", "rework", "release", "capacity",
}

func checkStudioAction(req protocol.StudioControl) error {
	if !slices.Contains(studioActions, req.Action) {
		return fmt.Errorf("unknown action %q (use %s)", req.Action, strings.Join(studioActions, ", "))
	}
	switch req.Action {
	case "note":
		if strings.TrimSpace(req.Assignment) == "" {
			return errors.New("note needs --note")
		}
	case "run-action", "dismiss-action":
		if req.ActionID == "" {
			return fmt.Errorf("%s needs --action-id, see kaji studio show", req.Action)
		}
	}
	return nil
}

// newStudioControlCmd applies an owner decision to one assignment against its latest version.
func newStudioControlCmd() *cobra.Command {
	var req protocol.StudioControl
	var note string
	var noWait bool
	cmd := &cobra.Command{
		Use:   "control <item-id> <action>",
		Short: "Apply an owner decision to a Studio assignment",
		Long: `Work: resume, resume-checkpoint, resume-review, recheck, stop. Queued work: note (with --note), hold, unhold, expedite, defer, cancel-queued.
Company: takeover, fund-next (with --budget or --max-turns), handoff (branch the signed-off result into its own checkout), open-pr (push that branch and open a draft pull request), restore-start, restore-result (open that version in a new checkout).
Proposed commands: run-action, dismiss-action (with --action-id).
Paused swarm: reinforce (--group, --role, --assignment, --depends-on), transfer (--member, --group), replace, rework, release (--member), capacity (--parallel).`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Action = args[1]
			if note != "" {
				req.Assignment = note
			}
			if err := checkStudioAction(req); err != nil {
				return err
			}
			timeout := 30 * time.Second
			background := !noWait && (req.Action == "open-pr" || req.Action == "run-action")
			if background {
				// The daemon ends a check or an action at the company's own limit.
				timeout = (protocol.MaxStudioCheckMinutes + 5) * time.Minute
			}
			return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				req.ItemID, req.UpdatedAt = it.ID, it.UpdatedAt
				item, err := cl.StudioControl(ctx, req)
				if err != nil {
					return err
				}
				if background {
					if item, err = awaitStudioAction(ctx, cl, item, req); err != nil {
						return err
					}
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
	f.BoolVar(&noWait, "no-wait", false, "Return at once from open-pr and run-action instead of waiting for the result")
	f.StringVar(&note, "note", "", "Handoff note for queued work")
	f.IntVar(&req.Member, "member", 0, "Swarm member number")
	f.StringVar(&req.Group, "group", "", "Swarm group")
	f.StringVar(&req.Role, "role", "", "Role of a swarm member")
	f.StringVar(&req.Assignment, "assignment", "", "Task of a swarm member")
	f.IntSliceVar(&req.DependsOn, "depends-on", nil, "Members a new swarm task waits for")
	f.IntVar(&req.Parallelism, "parallel", 0, "Swarm members working at once")
	cmd.MarkFlagsMutuallyExclusive("note", "assignment")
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
					p := op.Profile
					fmt.Printf("Company: %s, %d floors, %d desks\n", p.Kind, p.Floors, p.Headcount())
					today := op.Ledger.Days[op.Today]
					month, daily := studioLimitText(op.Limits)
					fmt.Printf("Today:  %d turns (limit: %s)\n", today, daily)
					fmt.Printf("Month:  $%.2f, %d turns%s (limit: %s)\n", op.Ledger.Total.USD, op.Ledger.Total.Turns, studioUnpriced(op.Ledger.Total), month)
					printStudioDepartments(op)
					printStudioFindings("", op.Attention)
					// Minutes lists all open work; what needs the owner is already above.
					attentionIDs := make(map[string]struct{}, len(op.Attention))
					for _, a := range op.Attention {
						attentionIDs[a.ItemID] = struct{}{}
					}
					underWay := make([]protocol.StudioFinding, 0, len(op.Minutes))
					for _, f := range op.Minutes {
						if _, shown := attentionIDs[f.ItemID]; !shown {
							underWay = append(underWay, f)
						}
					}
					printStudioFindings("Under way", underWay)
					printStudioFindings("Knowledge", op.Knowledge)
				})
				return nil
			})
		},
	}
}

// newStudioProfileCmd shows the host-wide company setup and edits it with the set subcommand.
func newStudioProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Show the company profile: type, floors, desks, work language and commission defaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				op, err := cl.StudioOperations(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(op.Profile, func() { writeStudioProfile(os.Stdout, op.Profile) })
				return nil
			})
		},
	}
	cmd.AddCommand(newStudioProfileSetCmd())
	return cmd
}

// studioProfileFlags holds the values of kaji studio profile set. Only flags the user passed are applied.
type studioProfileFlags struct {
	kind, language, leads                                                             string
	floors, hires, seats, turnMinutes, checkMinutes, repairs, members, parallel, hour int
}

func newStudioProfileSetCmd() *cobra.Command {
	var v studioProfileFlags
	cmd := &cobra.Command{
		Use:   "set",
		Short: "Change the company profile",
		Long:  "Change only the settings passed as flags. The daemon refuses a company smaller than the staff and open work already placed in it.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				op, err := cl.StudioOperations(ctx)
				if err != nil {
					return err
				}
				p, err := v.apply(cmd.Flags().Changed, op.Profile)
				if err != nil {
					return err
				}
				saved, err := cl.SetStudioProfile(ctx, p)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { writeStudioProfile(os.Stdout, saved) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&v.kind, "kind", "", "Company type: "+strings.Join(protocol.StudioKinds[:], ", "))
	f.IntVar(&v.floors, "floors", 0, fmt.Sprintf("Active floors counted from 1F (1–%d)", protocol.StudioFloors))
	f.IntVar(&v.hires, "hires", 0, fmt.Sprintf("Specialist desks in each room beside the head (1–%d)", protocol.MaxStudioHires))
	f.StringVar(&v.language, "language", "", `Language sessions write in: en, zh-Hans, ja, or "" to follow the owner`)
	f.IntVar(&v.seats, "seats", 0, "Default team size of a new commission (1 to --hires)")
	f.IntVar(&v.turnMinutes, "turn-minutes", 0, fmt.Sprintf("Default timeout of one session turn in managed work, unmanaged turns have no limit (1–%d)", protocol.MaxStudioTurnMinutes))
	f.IntVar(&v.checkMinutes, "check-minutes", 0, fmt.Sprintf("Default timeout of the check command and owner-run actions (1–%d)", protocol.MaxStudioCheckMinutes))
	f.IntVar(&v.repairs, "repairs", 0, fmt.Sprintf("Default automatic repairs of a failed design or engineering check (1–%d)", protocol.MaxStudioRepairs))
	f.IntVar(&v.members, "swarm-members", 0, fmt.Sprintf("Default members of a native swarm (2–%d)", protocol.MaxSwarmMembers))
	f.IntVar(&v.parallel, "swarm-parallel", 0, "Default swarm members working at once (1 to --swarm-members)")
	f.IntVar(&v.hour, "practice-hour", 0, "Local hour at which the practice office opens each day (0–23)")
	f.StringVar(&v.leads, "leads", "", fmt.Sprintf("Head of each of the %d cycle stages, comma-separated in cycle order", len(protocol.StudioCycle)))
	return cmd
}

// apply returns the current profile with every passed flag applied, validated locally before it is sent. It keeps the read revision so the daemon rejects a concurrent edit.
func (v studioProfileFlags) apply(changed func(string) bool, p protocol.StudioProfile) (protocol.StudioProfile, error) {
	p.Leads = slices.Clone(p.Leads)
	edited := false
	str := func(name string, dst *string, val string) {
		if changed(name) {
			*dst, edited = strings.TrimSpace(val), true
		}
	}
	num := func(name string, dst *int, val int) {
		if changed(name) {
			*dst, edited = val, true
		}
	}
	str("kind", &p.Kind, v.kind)
	str("language", &p.Language, v.language)
	num("floors", &p.Floors, v.floors)
	num("hires", &p.Hires, v.hires)
	num("seats", &p.Seats, v.seats)
	num("turn-minutes", &p.TurnMinutes, v.turnMinutes)
	num("check-minutes", &p.CheckMinutes, v.checkMinutes)
	num("repairs", &p.Repairs, v.repairs)
	num("swarm-members", &p.SwarmMembers, v.members)
	num("swarm-parallel", &p.SwarmParallel, v.parallel)
	num("practice-hour", &p.PracticeHour, v.hour)
	if changed("leads") {
		leads, err := parseStudioLeads(v.leads)
		if err != nil {
			return p, err
		}
		p.Leads, edited = leads, true
	}
	if !edited {
		return p, errors.New("nothing to change; pass at least one setting flag")
	}
	return p, p.Validate()
}

// parseStudioLeads reads one head name per cycle stage, separated by ASCII or full-width commas.
func parseStudioLeads(text string) ([]string, error) {
	names := strings.Split(strings.ReplaceAll(text, "，", ","), ",")
	if len(names) != len(protocol.StudioCycle) {
		return nil, fmt.Errorf("expected %d stage heads, got %d", len(protocol.StudioCycle), len(names))
	}
	for i, name := range names {
		if names[i] = strings.TrimSpace(name); names[i] == "" {
			return nil, fmt.Errorf("stage %d head has no name", i+1)
		}
	}
	return names, nil
}

func writeStudioProfile(w io.Writer, p protocol.StudioProfile) {
	kind := fmt.Sprintf("%s (%s)", p.Kind, protocol.StudioKindNoun(p.Kind))
	if p.Revision == 0 {
		kind += ", not set up"
	}
	language := "follows the owner"
	if p.Language != "" {
		language = fmt.Sprintf("%s (%s)", protocol.StudioLanguageName(p.Language), p.Language)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"Type:", kind},
		{"Floors:", fmt.Sprintf("%d (1F–%dF)", p.Floors, p.Floors)},
		{"Specialists:", fmt.Sprintf("%d per room", p.Hires)},
		{"Headcount:", strconv.Itoa(p.Headcount())},
		{"Language:", language},
		{"Team size:", strconv.Itoa(p.Seats)},
		{"Managed turn timeout:", fmt.Sprintf("%d min", p.TurnMinutes)},
		{"Check timeout:", fmt.Sprintf("%d min", p.CheckMinutes)},
		{"Repairs:", strconv.Itoa(p.Repairs)},
		{"Swarm:", fmt.Sprintf("%d members, %d at once", p.SwarmMembers, p.SwarmParallel)},
		{"Practice:", fmt.Sprintf("opens %02d:00", p.PracticeHour)},
	} {
		fmt.Fprintf(tw, "%s\t%s\n", row[0], row[1])
	}
	fmt.Fprintln(tw)
	if !cmdutil.FlagNoHeaders {
		fmt.Fprintln(tw, "STAGE\tROOM\tFLOOR\tHEAD")
	}
	for i, stage := range protocol.StudioCycle {
		fmt.Fprintf(tw, "%d\t%s\t%dF\t%s\n", i+1, stage.Room, p.StageLevel(i)+1, p.Lead(i))
	}
	_ = tw.Flush()
}
