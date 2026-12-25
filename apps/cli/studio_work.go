//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func listStudioItems(ctx context.Context, cl *client.Client) ([]protocol.BotItem, error) {
	list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(it protocol.BotItem) bool { return it.Studio == nil }), nil
}

// matchStudioItem accepts a full assignment ID or a unique prefix, with or without "studio-".
func matchStudioItem(items []protocol.BotItem, ref string) (protocol.BotItem, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.BotItem{}, errors.New("assignment ID is required")
	}
	var found []protocol.BotItem
	for _, it := range items {
		if it.ID == ref {
			return it, nil
		}
		if strings.HasPrefix(it.ID, ref) || strings.HasPrefix(it.ID, "studio-"+ref) {
			found = append(found, it)
		}
	}
	switch len(found) {
	case 0:
		return protocol.BotItem{}, fmt.Errorf("studio assignment not found: %s (see kaji studio ls --all)", ref)
	case 1:
		return found[0], nil
	}
	return protocol.BotItem{}, fmt.Errorf("assignment %q is ambiguous, it matches %d assignments", ref, len(found))
}

func findStudioItem(ctx context.Context, cl *client.Client, ref string) (protocol.BotItem, error) {
	items, err := listStudioItems(ctx, cl)
	if err != nil {
		return protocol.BotItem{}, err
	}
	return matchStudioItem(items, ref)
}

// studioStage names the approval gate of a cycle assignment. Cycles from releases with more stages keep their recorded number without a misleading total.
func studioStage(m *protocol.StudioMission) string {
	if m.Cycle == "" {
		return m.Room
	}
	if m.Stage >= len(protocol.StudioCycle) {
		return fmt.Sprintf("%d %s", m.Stage+1, m.Room)
	}
	return fmt.Sprintf("%d/%d %s", m.Stage+1, len(protocol.StudioCycle), m.Room)
}

func printStudioItem(it protocol.BotItem) {
	cmdutil.PrintOutput(it, func() {
		fmt.Println(it.ID)
		if !cmdutil.FlagQuiet {
			fmt.Printf("%s  %s  led by %s\n", it.Status, it.Studio.Phase, it.Studio.Lead)
		}
	})
}

// newStudioAssignCmd dispatches one assignment to a room, like the dispatch desk in the Studio screen.
func newStudioAssignCmd() *cobra.Command {
	var o protocol.StudioOrder
	var bot, project, recruit, provider, model string
	var floor int
	var practice, queue bool
	cmd := &cobra.Command{
		Use:   "assign <brief...>",
		Short: "Send one assignment to a department",
		Long:  "Send one assignment to a department. The head of the department leads it unless --bot names someone else. An empty department needs a lead: --recruit hires one, like the dispatch desk of the Studio screen. Use kaji studio order for a full company cycle.",
		Example: `  kaji studio assign --room design --practice "Sketch the onboarding flow"
  kaji studio assign --room engineering --project proj-1 --check "go test ./..." "Fix the login redirect"
  kaji studio assign --room launch --continue studio-1a2b --queue "Prepare release notes"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Brief = strings.Join(args, " ")
			floorSet := cmd.Flags().Changed("floor")
			if !floorSet {
				floor = 1
			} else if floor < 1 || floor > protocol.StudioFloors {
				return fmt.Errorf("--floor must be 1–%d", protocol.StudioFloors)
			}
			o.Level, o.Enqueue, o.Priority = floor-1, queue || o.Hold, 1
			if o.NativeSwarm = cmd.Flags().Changed("swarm"); !o.NativeSwarm {
				for _, name := range []string{"parallel", "quotas", "kickoff", "budget", "max-turns"} {
					if cmd.Flags().Changed(name) {
						return fmt.Errorf("--%s needs --swarm", name)
					}
				}
			}
			if !cmd.Flags().Changed("auto-resume") {
				o.AutoResume = o.Enqueue && !o.NativeSwarm && !o.Swarm
			}
			provider, model = strings.ToLower(strings.TrimSpace(provider)), strings.TrimSpace(model)
			if recruit == "" && (provider != "" || model != "") {
				return errors.New("--provider and --model describe the lead hired with --recruit")
			}
			if !slices.Contains(studioRooms, o.Room) {
				return fmt.Errorf("unknown room %q (use %s)", o.Room, strings.Join(studioRooms, ", "))
			}
			if o.Delivery && o.Room != "product" {
				return errors.New("--delivery needs --room product")
			}
			return cmdutil.WithClient(90*time.Second, func(ctx context.Context, cl *client.Client) error {
				var err error
				if o.ContinueFrom != "" {
					prior, err := findStudioItem(ctx, cl, o.ContinueFrom)
					if err != nil {
						return err
					}
					o.ContinueFrom, o.ProjectID = prior.ID, prior.Studio.ProjectID
					if bot == "" && recruit == "" && !floorSet && prior.Studio.Room == o.Room {
						bot, o.Level, floorSet = prior.BotID, prior.Studio.Level, true
					}
				} else if !practice {
					if o.ProjectID, err = studioProject(ctx, cl, project); err != nil {
						return fmt.Errorf("%w, or --practice for a fresh practice directory", err)
					}
				}
				if bot != "" {
					b, err := cl.GetBot(ctx, bot)
					if err != nil {
						return err
					}
					o.BotID = b.ID
				}
				if recruit == "" {
					staff, err := cl.StudioStaff(ctx)
					if err != nil {
						return err
					}
					if o.BotID, o.Level, err = studioLead(staff, o.Room, o.BotID, o.Level, floorSet); err != nil {
						return err
					}
				}
				o.Upper = o.Level > 0
				if o.NativeSwarm && o.Parallelism == 0 {
					op, err := cl.StudioOperations(ctx)
					if err != nil {
						return err
					}
					o.Parallelism = min(op.Profile.SwarmParallel, o.Seats)
				}
				if recruit != "" {
					if o.Swarm {
						// The daemon refuses another provider too, but only after the new lead has been hired.
						hired := provider
						if hired == "" {
							cfg, err := cl.GetDaemonConfig(ctx)
							if err != nil {
								return err
							}
							hired = cfg.DefaultProvider
						}
						if hired != "antigravity" {
							return errors.New("--agy-swarm needs an Antigravity lead; hire one with --provider antigravity")
						}
					}
					if err := cmdutil.CheckProviderAndModel(ctx, cl, provider, model, ""); err != nil {
						return err
					}
					// The same starter the Studio screen hires: it asks for permission and does nothing on its own.
					off := false
					b, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: recruit, Purpose: o.Room, Provider: provider, Model: model, PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
					if err != nil {
						return err
					}
					o.BotID = b.ID
				}
				item, err := cl.StudioOrder(ctx, o)
				if err != nil {
					if recruit != "" {
						return fmt.Errorf("%w (hired %s as %s; retry with --bot %s)", err, recruit, o.BotID, o.BotID)
					}
					return err
				}
				printStudioItem(item)
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Room, "room", "", "Department: "+strings.Join(studioRooms, ", "))
	f.IntVar(&floor, "floor", 0, "Floor, counted from 1F (default: where the department has its head)")
	f.StringVar(&bot, "bot", "", "Lead (bot ID or handle, default: the head of the room)")
	f.StringVar(&recruit, "recruit", "", "Hire a new lead with this name")
	f.StringVar(&provider, "provider", "", "Provider of the lead hired with --recruit")
	f.StringVar(&model, "model", "", "Model of the lead hired with --recruit")
	f.StringVar(&project, "project", "", "Project ID, name or directory (defaults to the project of the current workspace)")
	f.BoolVar(&practice, "practice", false, "Work in a fresh practice directory instead of a project")
	f.StringVar(&o.ContinueFrom, "continue", "", "Continue in the checkout of this earlier assignment")
	f.StringVar(&o.Criteria, "criteria", "", "Acceptance criteria")
	f.StringVar(&o.Check, "check", "", "Trusted shell command that verifies the result")
	f.IntVar(&o.Seats, "seats", 0, "Specialists on the team (default: the company team size)")
	f.BoolVar(&queue, "queue", false, "Queue the work instead of starting it now")
	f.BoolVar(&o.Hold, "hold", false, "Save it as a plan that starts only after kaji studio control <id> unhold")
	f.BoolVar(&o.AutoResume, "auto-resume", false, "Resume a checked handoff after a daemon restart (default: true for queued work)")
	f.BoolVar(&o.Delivery, "delivery", false, "Deliver a product across design, engineering and launch (product room)")
	f.BoolVar(&o.Swarm, "agy-swarm", false, "Let an Antigravity lead run its own swarm")
	f.IntVar(&o.Seats, "swarm", 0, fmt.Sprintf("Work as a swarm of this many members in parallel checkouts (2–%d)", protocol.MaxSwarmMembers))
	f.IntVar(&o.Parallelism, "parallel", 0, "Swarm members working at once (default: the company setting)")
	f.StringVar(&o.Quotas, "quotas", "", "Swarm groups as name=count, comma-separated")
	f.BoolVar(&o.Kickoff, "kickoff", false, "Hold a kickoff meeting before the swarm starts")
	f.Float64Var(&o.BudgetUSD, "budget", 0, "Swarm budget in USD")
	f.IntVar(&o.MaxTurns, "max-turns", 0, "Swarm turn ceiling including failures")
	_ = cmd.MarkFlagRequired("room")
	cmd.MarkFlagsMutuallyExclusive("project", "practice", "continue")
	cmd.MarkFlagsMutuallyExclusive("bot", "recruit")
	cmd.MarkFlagsMutuallyExclusive("seats", "swarm", "delivery", "agy-swarm")
	return cmd
}

var studioRooms = []string{"meeting", "product", "design", "engineering", "launch", "marketing", "support", "ops", "data", "security"}

// studioLead finds who leads a department and on which floor. An empty bot means the head of the room, and floorSet limits the search to level.
func studioLead(staff []protocol.StudioEmployee, room, bot string, level int, floorSet bool) (string, int, error) {
	var heads, matches []protocol.StudioEmployee
	for _, p := range staff {
		if p.Room != room || p.Seat != 0 {
			continue
		}
		heads = append(heads, p)
		if (bot == "" || p.ID == bot) && (!floorSet || p.Level == level) {
			matches = append(matches, p)
		}
	}
	floors := func(list []protocol.StudioEmployee) string {
		var out []string
		for _, p := range list {
			out = append(out, fmt.Sprintf("%dF (%s)", p.Level+1, p.Name))
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	switch {
	case len(matches) == 1:
		return matches[0].ID, matches[0].Level, nil
	case bot != "":
		return bot, level, nil
	case len(matches) > 1:
		return "", 0, fmt.Errorf("%s has heads on %s; choose one with --floor", room, floors(matches))
	case len(heads) > 0:
		return "", 0, fmt.Errorf("%s has no head on %dF, only on %s", room, level+1, floors(heads))
	}
	return "", 0, fmt.Errorf("%s has no head yet; hire one with --recruit <name> or choose a lead with --bot", room)
}

func newStudioReviseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revise <item-id> <feedback...>",
		Short: "Send a delivery that waits for review back to its team with feedback",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(90*time.Second, func(ctx context.Context, cl *client.Client) error {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				next, err := cl.StudioOrder(ctx, protocol.StudioOrder{ContinueFrom: it.ID, BotID: it.BotID, Feedback: strings.Join(args[1:], " ")})
				if err != nil {
					return err
				}
				printStudioItem(next)
				return nil
			})
		},
	}
}

func newStudioAcceptCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accept <item-id>",
		Short: "Sign off a delivery that waits for your review",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if it.Studio.Phase != "review" || it.Status != protocol.BotItemNeedsYou {
					return fmt.Errorf("%s is %s (%s), not waiting for review", it.ID, it.Status, it.Studio.Phase)
				}
				it.Status = protocol.BotItemClosed
				saved, err := cl.UpsertBotItem(ctx, it)
				if err != nil {
					return err
				}
				printStudioItem(saved)
				return nil
			})
		},
	}
}

func newStudioPackageCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "package <item-id>",
		Short: "Export an accepted release candidate as a local ZIP on the daemon host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				p, err := cl.StudioPackage(ctx, it)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() {
					fmt.Println(p.Path)
					if !cmdutil.FlagQuiet {
						fmt.Printf("%d bytes at %.12s\n", p.Bytes, p.Commit)
					}
				})
				return nil
			})
		},
	}
}

func newStudioShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <item-id>",
		Short: "Show one assignment: team, tasks, checks, decision and report",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(it, func() { writeStudioItem(os.Stdout, it) })
				return nil
			})
		},
	}
}

func writeStudioItem(w io.Writer, it protocol.BotItem) {
	m := it.Studio
	usage := fmt.Sprintf("%d turns, $%.2f", m.TurnsUsed(), m.PriorUSD+m.SpentUSD())
	if m.MaxTurns > 0 {
		usage += fmt.Sprintf(", ceiling %d turns", m.MaxTurns)
	}
	if m.BudgetUSD > 0 {
		usage += fmt.Sprintf(", budget $%.2f", m.BudgetUSD)
	}
	check := m.Check
	if e := m.Evidence; e != nil && check != "" {
		switch {
		case e.Passed():
			check += "  (passed)"
		case e.Failure != "":
			check += "  (failed: " + cmdutil.FirstLine(e.Failure) + ")"
		case e.ExitCode != nil:
			check += fmt.Sprintf("  (exit %d)", *e.ExitCode)
		}
	}
	priority := ""
	if it.Status == protocol.BotItemPlanned && m.Priority != 1 {
		priority = map[int]string{0: "deferred", 2: "expedited"}[m.Priority]
	}
	model := m.Provider
	if m.Model != "" {
		model += "/" + m.Model
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"ID", it.ID},
		{"Status", fmt.Sprintf("%s (%s)", it.Status, m.Phase)},
		{"Waiting for", cmdutil.FirstLine(it.WaitReason)},
		{"Priority", priority},
		{"Continues", m.Previous},
		{"Stage", studioStage(m)},
		{"Floor", fmt.Sprintf("%dF", m.Level+1)},
		{"Cycle", m.Cycle},
		{"Round", studioRound(m)},
		{"Next cycle", m.NextCycle},
		{"Lead", fmt.Sprintf("%s (%s)", m.Lead, model)},
		{"Project", m.ProjectID},
		{"Workspace", it.WorkspaceID},
		{"Session", it.SessionID},
		{"Usage", usage},
		{"Check", cmdutil.FirstLine(check)},
		{"Changes", studioChanges(m)},
		{"Repairs", studioRepairs(m)},
		{"Decision", strings.TrimSpace(m.Decision + "  " + cmdutil.FirstLine(m.DecisionReason))},
	} {
		if strings.TrimSpace(row[1]) != "" {
			fmt.Fprintf(tw, "%s:\t%s\n", row[0], row[1])
		}
	}
	_ = tw.Flush()
	section := func(title, body string) {
		if body = strings.TrimSpace(body); body != "" {
			fmt.Fprintf(w, "\n%s\n%s\n", title, body)
		}
	}
	if strings.Contains(strings.TrimSpace(it.WaitReason), "\n") {
		section("Waiting for", it.WaitReason)
	}
	section("Brief", it.Title)
	section("Criteria", m.Criteria)
	section("Feedback", m.Feedback)
	section("Rework", m.ReworkReason)
	section("Meeting minutes", m.Minutes)
	var team strings.Builder
	for i, h := range m.Hires {
		status := ""
		if i < len(m.Tasks) {
			status = m.Tasks[i].Status
		}
		fmt.Fprintf(&team, "%d. %s  %s", i+1, cmdutil.OrDash(h.Name), h.Role)
		if h.Group != "" {
			fmt.Fprintf(&team, " [%s]", h.Group)
		}
		if status != "" {
			fmt.Fprintf(&team, "  %s", status)
		}
		if h.SessionID != "" {
			fmt.Fprintf(&team, "  %s", h.SessionID)
		}
		fmt.Fprintf(&team, "\n   %s\n", cmdutil.FirstLine(h.Task))
		if i < len(m.Tasks) {
			if deps := m.Tasks[i].DependsOn; len(deps) > 0 {
				fmt.Fprintf(&team, "   after %s\n", strings.Trim(strings.ReplaceAll(fmt.Sprint(deps), " ", ", "), "[]"))
			}
			if failure := m.Tasks[i].Failure; failure != "" {
				fmt.Fprintf(&team, "   failed: %s\n", cmdutil.FirstLine(failure))
			}
		}
	}
	section("Team", team.String())
	var actions strings.Builder
	for _, a := range m.Actions {
		fmt.Fprintf(&actions, "%s  %s", a.ID, a.Status)
		if a.ExitCode != nil {
			fmt.Fprintf(&actions, "  exit %d", *a.ExitCode)
		}
		// The owner approves exactly this command, so show all of it.
		fmt.Fprintf(&actions, "\n   %s\n", strings.ReplaceAll(strings.TrimSpace(a.Command), "\n", "\n   "))
		for _, text := range []string{a.Reason, a.Output} {
			if text = strings.TrimSpace(text); text != "" {
				fmt.Fprintf(&actions, "   %s\n", strings.ReplaceAll(text, "\n", "\n   "))
			}
		}
	}
	section("Proposed actions", actions.String())
	var notes strings.Builder
	for _, c := range it.Comments {
		fmt.Fprintf(&notes, "%s  %s: %s\n", c.CreatedAt.Local().Format("2006-01-02 15:04"), cmdutil.FirstNonEmpty(c.AuthorName, c.AuthorType), c.Body)
	}
	section("Notes", notes.String())
	section("Report", it.Summary)
	if e := m.Evidence; e != nil && !e.Passed() {
		section("Check output", strings.TrimSpace(e.Failure+"\n"+e.Output))
	}
	section("Quality reviews", studioQuality(m.QualityRounds))
	section("Signals", m.SignalReport)
	if s := m.Strategy; s != nil {
		section("Strategy: "+s.Action, s.Reason)
	}
	if h := m.Handoff; h != nil {
		section("Handoff", strings.TrimSpace(fmt.Sprintf("branch %s at %.12s\n%s", h.Branch, h.Commit, strings.TrimSpace(h.ChangeRequest+"\n"+strings.TrimSpace(h.ChangeRequestStatus+" "+h.ChangeRequestError)))))
	}
}

// newStudioWatchCmd follows assignments until they need the owner, so a script can wait for work it dispatched.
func newStudioWatchCmd() *cobra.Command {
	var cycle string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "watch [item-id]",
		Short: "Follow progress until the work is done or needs you",
		Long:  "Print every change of an assignment, or of a whole cycle with --cycle, and return once it is closed or waits for you. Work that was interrupted, cancelled, sent back or is blocked by an earlier decision ends the command with an error. Without a target, follow the entire office until interrupted. With --json each change is one JSON line.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			if cycle != "" && len(args) > 0 {
				return errors.New("choose either an assignment or --cycle")
			}
			ctx, cancel := cmdutil.SignalContext()
			defer cancel()
			if timeout > 0 {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeoutCause(ctx, timeout, fmt.Errorf("still running after %s", timeout))
				defer stop()
			}
			wake := make(chan struct{}, 1)
			notify := func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			}
			lost := make(chan error, 1)
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{
				OnBotItemChanged: func(protocol.BotItem) { notify() },
				// Deleting an assignment is announced only as a change of its bot.
				OnBotChanged: func(protocol.BotChangedEvent) { notify() },
				OnDisconnect: func(err error) {
					if err == nil {
						err = errors.New("connection to daemon closed")
					}
					select {
					case lost <- err:
					default:
					}
				},
			})
			if err != nil {
				return err
			}
			defer cl.Close()
			ref := ""
			if len(args) > 0 {
				it, err := findStudioItem(ctx, cl, args[0])
				if err != nil {
					return err
				}
				ref = it.ID
			}
			follow := ref == "" && cycle == ""
			seen := map[string]string{}
			first := true
			for {
				all, err := listStudioItems(ctx, cl)
				if err != nil {
					if ctx.Err() != nil {
						return watchEnd(ctx, follow)
					}
					return err
				}
				items := slices.DeleteFunc(slices.Clone(all), func(it protocol.BotItem) bool {
					return ref != "" && it.ID != ref || cycle != "" && it.Studio.Cycle != cycle
				})
				if len(items) == 0 && !follow {
					return errors.New("assignment not found")
				}
				slices.SortStableFunc(items, func(a, b protocol.BotItem) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
				for _, it := range items {
					line := studioProgress(it)
					// The whole office starts with its open work only.
					if seen[it.ID] != line && !(first && follow && it.Status == protocol.BotItemClosed) {
						writeStudioChange(cmd.OutOrStdout(), it, line)
					}
					seen[it.ID] = line
				}
				first = false
				if !follow {
					if done, err := studioSettled(items, all); done {
						return err
					}
				}
				select {
				case <-ctx.Done():
					return watchEnd(ctx, follow)
				case err := <-lost:
					return err
				case <-wake:
				}
			}
		},
	}
	cmd.Flags().StringVar(&cycle, "cycle", "", "Follow every stage of this cycle")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Give up after this long, e.g. 30m (default: no limit)")
	return cmd
}

// watchEnd treats Ctrl+C as the normal end of an open-ended watch and as a failure when a result was expected.
func watchEnd(ctx context.Context, follow bool) error {
	if follow && errors.Is(context.Cause(ctx), context.Canceled) {
		return nil
	}
	return context.Cause(ctx)
}

func studioProgress(it protocol.BotItem) string {
	m := it.Studio
	parts := []string{string(it.Status), m.Phase, studioStage(m), m.Lead}
	if m.Decision != "" {
		parts = append(parts, m.Decision)
	}
	if n := len(m.Tasks); n > 0 {
		done := 0
		for _, t := range m.Tasks {
			if t.Status == "integrated" {
				done++
			}
		}
		parts = append(parts, fmt.Sprintf("%d/%d tasks", done, n))
	}
	if it.WaitReason != "" {
		parts = append(parts, cmdutil.FirstLine(it.WaitReason))
	}
	return strings.Join(parts, "  ")
}

func writeStudioChange(w io.Writer, it protocol.BotItem, line string) {
	if cmdutil.StructuredOutput() {
		b, _ := json.Marshal(it)
		fmt.Fprintln(w, string(b))
		return
	}
	fmt.Fprintf(w, "%s  %s  %s\n", it.UpdatedAt.Local().Format("15:04:05"), it.ID, line)
}

// studioSettled reports whether followed work ended or waits for the owner. Work that ended without a delivery is an error, so scripts do not mistake it for one. all holds every assignment, to explain queued work that waits behind another.
func studioSettled(followed, all []protocol.BotItem) (bool, error) {
	var ended, blocked error
	open := false
	for _, it := range followed {
		phase := it.Studio.Phase
		switch it.Status {
		case protocol.BotItemNeedsYou:
			if phase == "stopped" || phase == "queue-error" {
				return true, fmt.Errorf("%s did not finish: %s", it.ID, cmdutil.OrDash(cmdutil.FirstLine(cmdutil.FirstNonEmpty(it.WaitReason, it.Studio.DecisionReason))))
			}
			return true, nil
		case protocol.BotItemClosed:
			if phase == "cancelled" {
				ended = fmt.Errorf("%s was cancelled", it.ID)
			} else if phase == "returned" && len(followed) == 1 {
				ended = fmt.Errorf("%s was sent back for revision", it.ID)
				if next, ok := studioRevision(all, it.ID); ok {
					ended = fmt.Errorf("%w, continue with %s", ended, next.ID)
				}
			}
		case protocol.BotItemPlanned:
			if err := studioBlocker(it, all); err != nil {
				blocked = err
			} else {
				open = true
			}
		default:
			open = true
		}
	}
	if open {
		return false, nil
	}
	if blocked != nil {
		return true, blocked
	}
	return true, ended
}

// studioBlocker names the owner decision that planned work waits for, directly or through the work before it.
func studioBlocker(it protocol.BotItem, all []protocol.BotItem) error {
	for range len(all) + 1 {
		switch {
		case it.Status == protocol.BotItemNeedsYou:
			return fmt.Errorf("waiting for your decision on %s; accept or revise it first", it.ID)
		case it.Status != protocol.BotItemPlanned && it.Studio.Phase != "returned":
			return nil
		case it.Studio.Phase == "held":
			return fmt.Errorf("%s is held; start it with kaji studio control %s unhold", it.ID, it.ID)
		}
		var next protocol.BotItem
		found := false
		if it.Studio.Phase == "returned" {
			next, found = studioRevision(all, it.ID)
		} else if i := slices.IndexFunc(all, func(p protocol.BotItem) bool { return p.ID == it.Studio.Previous }); i >= 0 {
			next, found = all[i], true
		}
		if !found {
			return nil
		}
		it = next
	}
	return nil
}

// studioRevision returns the assignment that reworks a returned delivery.
func studioRevision(all []protocol.BotItem, id string) (protocol.BotItem, bool) {
	i := slices.IndexFunc(all, func(it protocol.BotItem) bool { return it.Studio.Previous == id && it.Studio.Feedback != "" })
	if i < 0 {
		return protocol.BotItem{}, false
	}
	return all[i], true
}

// awaitStudioAction waits for a pull request or an approved command, which the daemon finishes after it answered the request.
func awaitStudioAction(ctx context.Context, cl *client.Client, item protocol.BotItem, req protocol.StudioControl) (protocol.BotItem, error) {
	for {
		if done, err := studioActionResult(item, req); done {
			return item, err
		}
		select {
		case <-ctx.Done():
			return item, ctx.Err()
		case <-time.After(time.Second):
		}
		var err error
		if item, err = findStudioItem(ctx, cl, item.ID); err != nil {
			return item, err
		}
	}
}

func studioActionResult(item protocol.BotItem, req protocol.StudioControl) (bool, error) {
	if req.Action == "open-pr" {
		h := item.Studio.Handoff
		if h == nil || h.ChangeRequestStatus == "" {
			return true, nil
		}
		if h.ChangeRequestStatus == "failed" {
			return true, fmt.Errorf("pull request failed: %s", h.ChangeRequestError)
		}
		return false, nil
	}
	for _, a := range item.Studio.Actions {
		if a.ID != req.ActionID {
			continue
		}
		if a.Status == "failed" {
			return true, fmt.Errorf("action %s failed: %s", a.ID, cmdutil.OrDash(strings.TrimSpace(a.Output)))
		}
		return a.Status != "running", nil
	}
	return true, nil
}
