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
	var bot, project string
	var floor int
	var practice, queue bool
	cmd := &cobra.Command{
		Use:   "assign <brief...>",
		Short: "Send one assignment to a department",
		Long:  "Send one assignment to a department. The head of the room on that floor leads it unless --bot names someone else. Use kaji studio order for a full company cycle.",
		Example: `  kaji studio assign --room design --practice "Sketch the onboarding flow"
  kaji studio assign --room engineering --project proj-1 --check "go test ./..." "Fix the login redirect"
  kaji studio assign --room launch --continue studio-1a2b --queue "Prepare release notes"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Brief = strings.Join(args, " ")
			if floor < 1 || floor > protocol.StudioFloors {
				return fmt.Errorf("--floor must be 1–%d", protocol.StudioFloors)
			}
			o.Level = floor - 1
			o.Upper, o.Enqueue, o.Priority = o.Level > 0, queue || o.Hold, 1
			if o.NativeSwarm = cmd.Flags().Changed("swarm"); !o.NativeSwarm {
				for _, name := range []string{"parallel", "quotas", "kickoff", "budget", "max-turns"} {
					if cmd.Flags().Changed(name) {
						return fmt.Errorf("--%s needs --swarm", name)
					}
				}
			}
			return cmdutil.WithClient(90*time.Second, func(ctx context.Context, cl *client.Client) error {
				var err error
				if o.ContinueFrom != "" {
					prior, err := findStudioItem(ctx, cl, o.ContinueFrom)
					if err != nil {
						return err
					}
					o.ContinueFrom, o.ProjectID = prior.ID, prior.Studio.ProjectID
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
				} else {
					staff, err := cl.StudioStaff(ctx)
					if err != nil {
						return err
					}
					if o.BotID, err = studioHead(staff, o.Room, o.Level); err != nil {
						return err
					}
				}
				if o.NativeSwarm && o.Parallelism == 0 {
					op, err := cl.StudioOperations(ctx)
					if err != nil {
						return err
					}
					o.Parallelism = min(op.Profile.SwarmParallel, o.Seats)
				}
				item, err := cl.StudioOrder(ctx, o)
				if err != nil {
					return err
				}
				printStudioItem(item)
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.Room, "room", "", "Department: "+strings.Join(studioRooms, ", "))
	f.IntVar(&floor, "floor", 1, "Floor, counted from 1F")
	f.StringVar(&bot, "bot", "", "Lead (bot ID or handle, default: the head of the room)")
	f.StringVar(&project, "project", "", "Project ID (defaults to the project of the current workspace)")
	f.BoolVar(&practice, "practice", false, "Work in a fresh practice directory instead of a project")
	f.StringVar(&o.ContinueFrom, "continue", "", "Continue in the checkout of this earlier assignment")
	f.StringVar(&o.Criteria, "criteria", "", "Acceptance criteria")
	f.StringVar(&o.Check, "check", "", "Trusted shell command that verifies the result")
	f.IntVar(&o.Seats, "seats", 0, "Specialists on the team (default: the company team size)")
	f.BoolVar(&queue, "queue", false, "Queue the work instead of starting it now")
	f.BoolVar(&o.Hold, "hold", false, "Save it as a plan that starts only after kaji studio control <id> unhold")
	f.BoolVar(&o.AutoResume, "auto-resume", false, "Resume a checked handoff after a daemon restart")
	f.IntVar(&o.Seats, "swarm", 0, fmt.Sprintf("Work as a swarm of this many members in parallel checkouts (2–%d)", protocol.MaxSwarmMembers))
	f.IntVar(&o.Parallelism, "parallel", 0, "Swarm members working at once (default: the company setting)")
	f.StringVar(&o.Quotas, "quotas", "", "Swarm groups as name=count, comma-separated")
	f.BoolVar(&o.Kickoff, "kickoff", false, "Hold a kickoff meeting before the swarm starts")
	f.Float64Var(&o.BudgetUSD, "budget", 0, "Swarm budget in USD")
	f.IntVar(&o.MaxTurns, "max-turns", 0, "Swarm turn ceiling including failures")
	_ = cmd.MarkFlagRequired("room")
	cmd.MarkFlagsMutuallyExclusive("project", "practice", "continue")
	cmd.MarkFlagsMutuallyExclusive("seats", "swarm")
	return cmd
}

var studioRooms = []string{"meeting", "product", "design", "engineering", "launch", "marketing", "support", "ops", "data", "security"}

// studioHead returns the manager bot seated at the head of a room.
func studioHead(staff []protocol.StudioEmployee, room string, level int) (string, error) {
	if !slices.Contains(studioRooms, room) {
		return "", fmt.Errorf("unknown room %q (use %s)", room, strings.Join(studioRooms, ", "))
	}
	for _, p := range staff {
		if p.Room == room && p.Level == level && p.Seat == 0 {
			return p.ID, nil
		}
	}
	return "", fmt.Errorf("%s on %dF has no head yet; choose a lead with --bot (see kaji bot ls)", room, level+1)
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
	model := m.Provider
	if m.Model != "" {
		model += "/" + m.Model
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, row := range [][2]string{
		{"ID", it.ID},
		{"Status", fmt.Sprintf("%s (%s)", it.Status, m.Phase)},
		{"Waiting for", it.WaitReason},
		{"Stage", studioStage(m)},
		{"Floor", fmt.Sprintf("%dF", m.Level+1)},
		{"Cycle", m.Cycle},
		{"Lead", fmt.Sprintf("%s (%s)", m.Lead, model)},
		{"Project", m.ProjectID},
		{"Workspace", it.WorkspaceID},
		{"Agent", it.AgentID},
		{"Usage", usage},
		{"Check", cmdutil.FirstLine(check)},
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
	section("Brief", it.Title)
	section("Criteria", m.Criteria)
	section("Feedback", m.Feedback)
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
		if h.AgentID != "" {
			fmt.Fprintf(&team, "  %s", h.AgentID)
		}
		fmt.Fprintf(&team, "\n   %s\n", cmdutil.FirstLine(h.Task))
	}
	section("Team", team.String())
	var actions strings.Builder
	for _, a := range m.Actions {
		fmt.Fprintf(&actions, "%s  %s  %s\n", a.ID, a.Status, cmdutil.FirstLine(a.Command))
	}
	section("Proposed actions", actions.String())
	section("Report", it.Summary)
	if s := m.Strategy; s != nil {
		section("Strategy: "+s.Action, s.Reason)
	}
	if h := m.Handoff; h != nil {
		section("Handoff", strings.TrimSpace(fmt.Sprintf("branch %s at %.12s\n%s", h.Branch, h.Commit, h.ChangeRequest)))
	}
}

// newStudioWatchCmd follows assignments until they need the owner, so a script can wait for work it dispatched.
func newStudioWatchCmd() *cobra.Command {
	var cycle string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "watch [item-id]",
		Short: "Follow progress until the work is done or needs you",
		Long:  "Print every change of an assignment, or of a whole cycle with --cycle, and return once it is closed or waits for you. An interrupted assignment ends the command with an error. Without a target, follow the entire office until interrupted. With --json each change is one JSON line.",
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
			lost := make(chan error, 1)
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{
				OnBotItemChanged: func(protocol.BotItem) {
					select {
					case wake <- struct{}{}:
					default:
					}
				},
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
				items, err := listStudioItems(ctx, cl)
				if err != nil {
					if ctx.Err() != nil {
						return watchEnd(ctx, follow)
					}
					return err
				}
				items = slices.DeleteFunc(items, func(it protocol.BotItem) bool {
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
					if done, err := studioSettled(items); done {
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

// studioSettled reports whether followed work ended or waits for the owner. Interrupted work is an error, so scripts do not mistake it for a delivery.
func studioSettled(items []protocol.BotItem) (bool, error) {
	open := false
	for _, it := range items {
		if it.Status == protocol.BotItemNeedsYou {
			if it.Studio.Phase == "stopped" {
				return true, fmt.Errorf("%s was interrupted: %s", it.ID, cmdutil.OrDash(cmdutil.FirstLine(cmdutil.FirstNonEmpty(it.WaitReason, it.Studio.DecisionReason))))
			}
			return true, nil
		}
		open = open || it.Status != protocol.BotItemClosed
	}
	return !open, nil
}
