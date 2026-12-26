//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// arenaGroup is one arena as arena ls prints it.
type arenaGroup struct {
	GroupID string               `json:"groupId"`
	Prompt  string               `json:"prompt,omitempty"`
	Lanes   []protocol.ArenaLane `json:"lanes"`
}

// NewArenaCmd gives one prompt to several sessions, each in its own worktree, and keeps the best result.
func NewArenaCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "arena", Short: "Give several agents the same prompt in their own worktrees and keep the best result"}
	cmd.AddCommand(newArenaLaunchCmd(), newArenaLsCmd(), newArenaCheckCmd(), newArenaAdoptCmd(), newArenaStandingsCmd())
	return cmd
}

// parseArenaSlot reads an --agent value: provider[/model][,mode=…][,thinking=…][,label=…].
func parseArenaSlot(raw string) (protocol.ArenaSlot, error) {
	parts := strings.Split(raw, ",")
	provider, model, _ := strings.Cut(strings.TrimSpace(parts[0]), "/")
	if provider == "" || strings.Contains(provider, "=") {
		return protocol.ArenaSlot{}, fmt.Errorf("--agent %q must start with a provider or provider/model", raw)
	}
	slot := protocol.ArenaSlot{Provider: provider, Model: model}
	for _, p := range parts[1:] {
		key, value, ok := strings.Cut(p, "=")
		value = strings.TrimSpace(value)
		if !ok || value == "" {
			return protocol.ArenaSlot{}, fmt.Errorf("--agent %q: want mode=, thinking= or label= after the provider, not %q", raw, p)
		}
		switch strings.TrimSpace(key) {
		case "mode":
			slot.Mode = value
		case "thinking":
			slot.ThinkingOption = value
		case "label":
			slot.Label = value
		default:
			return protocol.ArenaSlot{}, fmt.Errorf("--agent %q: unknown setting %q (want mode, thinking or label)", raw, key)
		}
	}
	return slot, nil
}

func newArenaLaunchCmd() *cobra.Command {
	var agents []string
	var req protocol.ArenaLaunchRequest
	cmd := &cobra.Command{
		Use:     "launch <prompt>",
		Short:   "Start one session per --agent on the same prompt, each on its own branch and worktree",
		Long:    "Start one session per --agent on the same prompt, each on its own branch and worktree. It branches off --workspace, else --cwd, else the workspace this command runs in, else the current directory, which must be a Git repository.",
		Example: "  kaji arena launch \"Fix the flaky login test\" --agent claude/claude-opus-4-8 --agent codex,label=Codex --check \"make test\"\n  kaji arena ls\n  kaji arena adopt <workspace-id>",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Prompt = strings.TrimSpace(strings.Join(args, " "))
			if req.Prompt == "" {
				return errors.New("the prompt is empty")
			}
			if len(agents) < 2 {
				return errors.New("an arena needs at least two --agent values to compare")
			}
			for _, raw := range agents {
				slot, err := parseArenaSlot(raw)
				if err != nil {
					return err
				}
				req.Slots = append(req.Slots, slot)
			}
			if req.Cwd != "" {
				dir, err := cmdutil.WorkingDir(req.Cwd)
				if err != nil {
					return err
				}
				req.Cwd = dir
			}
			// With a key the daemon keeps the lanes that started when another one fails, and a rerun starts only the missing ones.
			if req.IdempotencyKey == "" {
				req.IdempotencyKey = uuid.NewString()
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout+cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				if req.Check != "" {
					if err := requireArenaChecks(cl); err != nil {
						return err
					}
				}
				dir := req.Cwd
				if req.BaseWorkspaceID != "" {
					ws, err := cmdutil.FindWorkspace(ctx, cl, req.BaseWorkspaceID)
					if err != nil {
						return err
					}
					req.BaseWorkspaceID, dir = ws.ID, ws.Cwd
				} else if req.Cwd == "" {
					if ws, err := cmdutil.ResolveCurrentWorkspace(ctx, cl, ""); err == nil {
						req.BaseWorkspaceID, dir = ws.ID, ws.Cwd
					} else if req.Cwd, err = os.Getwd(); err != nil {
						return err
					} else {
						dir = req.Cwd
					}
				}
				// Checked before the worktrees are created, so that a refused arena leaves none behind.
				for i, slot := range req.Slots {
					p, err := cmdutil.FindProvider(ctx, cl, slot.Provider)
					if err == nil {
						err = cmdutil.CheckProviderReady(p)
					}
					if err == nil {
						_, err = cmdutil.CheckProviderChoice(ctx, cl, p, cmdutil.ProviderChoice{Model: slot.Model, Mode: slot.Mode, Thinking: slot.ThinkingOption, Dir: dir})
					}
					if err != nil {
						return fmt.Errorf("arena lane %d: %w", i+1, err)
					}
				}
				res, err := cl.LaunchArena(ctx, req)
				if err != nil {
					return err
				}
				ids := make([]string, len(res.Lanes))
				for i, l := range res.Lanes {
					ids[i] = l.Workspace.ID
				}
				cmdutil.PrintOutputIDs(res, ids, func() {
					fmt.Printf("Arena %s\n", res.GroupID)
					printArenaLanes(res.Lanes)
				})
				if len(res.Failures) == 0 {
					return nil
				}
				return arenaFailure(res.Failures, len(req.Slots), req.IdempotencyKey)
			})
		},
	}
	f := cmd.Flags()
	f.StringArrayVar(&agents, "agent", nil, "An agent to enter as provider[/model][,mode=…][,thinking=…][,label=…] (repeatable, at least two)")
	refVar(f, &req.BaseWorkspaceID, "workspace", "Workspace whose repository and base branch to use")
	refVar(f, &req.Cwd, "cwd", "Repository to work in")
	f.StringVar(&req.BaseBranch, "base", "", "Branch the worktrees start from (default: the workspace's base branch or the repository's default branch)")
	f.StringVar(&req.Check, "check", "", "Command that judges each entry's work, such as the project's tests; it runs in the entry's folder each time its session finishes a turn")
	f.StringVar(&req.Title, "title", "", "Title of the workspaces (default: the base workspace's or the directory's name)")
	refVar(f, &req.IdempotencyKey, "idempotency-key", "Make the launch safe to retry: rerunning the same command with the same key keeps the sessions already started")
	cmd.MarkFlagsMutuallyExclusive("workspace", "cwd")
	return cmd
}

// arenaFailure says which sessions did not start and which of them a rerun with the same key starts.
func arenaFailure(failures []protocol.ArenaLaneFailure, slots int, key string) error {
	msgs := make([]string, len(failures))
	var again, final []string
	for i, f := range failures {
		msgs[i] = f.Label + ": " + f.Error
		if f.Final {
			final = append(final, f.Label)
		} else {
			again = append(again, f.Label)
		}
	}
	msg := fmt.Sprintf("%d of %d sessions did not start (%s)", len(failures), slots, strings.Join(msgs, "; "))
	if len(again) > 0 {
		msg += fmt.Sprintf("; rerun the same command with --idempotency-key %s to start only %s", key, strings.Join(again, ", "))
	}
	if len(final) > 0 {
		msg += fmt.Sprintf("; this key cannot start %s any more: look for an arena/ worktree it left with git worktree list, and launch again with another key", strings.Join(final, ", "))
	}
	return errors.New(msg)
}

func printArenaLanes(lanes []protocol.ArenaLane) {
	rows := make([][]string, len(lanes))
	for i, l := range lanes {
		sessionID, status := "", ""
		if l.Session != nil {
			sessionID, status = l.Session.ID, string(l.Session.Status)
		}
		rows[i] = []string{l.Workspace.ID, l.Workspace.Title, cmdutil.OrDash(l.Workspace.Branch), cmdutil.OrDash(sessionID), cmdutil.OrDash(status), cmdutil.OrDash(string(l.Workspace.BoardStatus)), arenaCheckText(l.Workspace.ArenaCheck)}
	}
	cmdutil.PrintTable([]string{"WORKSPACE", "TITLE", "BRANCH", "SESSION", "STATUS", "COLUMN", "CHECK"}, rows)
}

func arenaCheckText(c *protocol.ArenaCheck) string {
	switch {
	case c == nil:
		return "-"
	case c.Status == "":
		return "waiting"
	case c.Status == protocol.ArenaCheckFailed && c.ExitCode > 0:
		return fmt.Sprintf("failed (exit %d)", c.ExitCode)
	}
	return c.Status
}

// requireArenaChecks refuses what an older daemon would drop without a word.
func requireArenaChecks(cl *client.Client) error {
	if !cl.ServerInfo().Features.ArenaChecks {
		return errors.New("this daemon is too old for arena checks; update it first")
	}
	return nil
}

func newArenaCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check <workspace>",
		Short: "Run an arena entry's check again and wait for its outcome",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(arenaCheckWait, func(ctx context.Context, cl *client.Client) error {
				if err := requireArenaChecks(cl); err != nil {
					return err
				}
				ws, err := cmdutil.FindWorkspace(ctx, cl, args[0])
				if err != nil {
					return err
				}
				var before time.Time
				if ws.ArenaCheck != nil && ws.ArenaCheck.FinishedAt != nil {
					before = *ws.ArenaCheck.FinishedAt
				}
				if err := cl.RunArenaCheck(ctx, ws.ID); err != nil {
					return err
				}
				tick := time.NewTicker(time.Second)
				defer tick.Stop()
				for {
					ws, err = cmdutil.FindWorkspace(ctx, cl, ws.ID)
					if err != nil {
						return err
					}
					if c := ws.ArenaCheck; c != nil && c.FinishedAt != nil && c.FinishedAt.After(before) {
						cmdutil.PrintOutput(c, func() {
							if c.Output != "" {
								fmt.Println(c.Output)
							}
							fmt.Println(arenaCheckText(c))
						})
						if c.Status != protocol.ArenaCheckPassed {
							return fmt.Errorf("the check of %s failed", ws.Title)
						}
						return nil
					}
					select {
					case <-tick.C:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
			})
		},
	}
}

// arenaCheckWait covers a check that waits for others before it runs.
const arenaCheckWait = 45 * time.Minute

func newArenaStandingsCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "standings",
		Short: "Show how often each agent's work was kept in the decided arenas",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := requireArenaChecks(cl); err != nil {
					return err
				}
				if project != "" {
					if _, err := projectDir(ctx, cl, project); err != nil {
						return err
					}
				}
				list, err := cl.ArenaStandings(ctx, project)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No arena was decided yet.")
						return
					}
					rows := make([][]string, len(list))
					for i, s := range list {
						passed := "-"
						if s.Checked > 0 {
							passed = fmt.Sprintf("%d of %d", s.Passed, s.Checked)
						}
						rows[i] = []string{s.Provider, cmdutil.OrDash(s.Model), fmt.Sprintf("%d of %d", s.Kept, s.Entered), passed}
					}
					cmdutil.PrintTable([]string{"AGENT", "MODEL", "KEPT", "PASSED THE CHECK"}, rows)
				})
				return nil
			})
		},
	}
	refVar(cmd.Flags(), &project, "project", "Count only the arenas of this project")
	return cmd
}

func newArenaLsCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List arenas with the workspace, branch and session of each entry",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListWorkspaces(ctx, all)
				if err != nil {
					return err
				}
				sessions, err := cl.ListSessions(ctx, "", all)
				if err != nil {
					return err
				}
				groups := arenaGroups(list, sessions)
				cmdutil.PrintOutput(groups, func() {
					for i, g := range groups {
						if i > 0 {
							fmt.Println()
						}
						fmt.Printf("Arena %s  %s\n", g.GroupID, cmdutil.OneLine(g.Prompt, 80))
						printArenaLanes(g.Lanes)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include archived workspaces")
	return cmd
}

// arenaGroups collects the workspaces of each arena, in the order the daemon lists them, with the session the arena started in each.
func arenaGroups(list []protocol.Workspace, sessions []protocol.SessionSnapshot) []arenaGroup {
	first := map[string]protocol.SessionSnapshot{}
	for _, ag := range sessions {
		if cur, ok := first[ag.WorkspaceID]; ag.ParentSessionID == "" && (!ok || ag.CreatedAt.Before(cur.CreatedAt)) {
			first[ag.WorkspaceID] = ag
		}
	}
	groups := []arenaGroup{}
	at := map[string]int{}
	for _, ws := range list {
		if ws.ArenaGroupID == "" {
			continue
		}
		i, ok := at[ws.ArenaGroupID]
		if !ok {
			i = len(groups)
			at[ws.ArenaGroupID] = i
			groups = append(groups, arenaGroup{GroupID: ws.ArenaGroupID, Prompt: ws.ArenaPrompt})
		}
		lane := protocol.ArenaLane{Workspace: ws}
		if ag, ok := first[ws.ID]; ok {
			lane.Session = &ag
		}
		groups[i].Lanes = append(groups[i].Lanes, lane)
	}
	return groups
}

func newArenaAdoptCmd() *cobra.Command {
	var keep bool
	cmd := &cobra.Command{
		Use:   "adopt <workspace>",
		Short: "Merge an arena entry's branch into the repository and archive the other entries",
		Long:  "Merge an arena entry's branch into the branch checked out in the repository and archive the other entries' workspaces. Only committed work is merged, so an entry with uncommitted changes or with nothing to merge is refused, and no entry is archived then.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.MergeTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cmdutil.FindWorkspace(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if ws.ArenaGroupID == "" {
					return fmt.Errorf("workspace %s is not part of an arena", ws.ID)
				}
				res, err := cl.AdoptArenaWinner(ctx, ws.ID, !keep)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Println(res.Message)
					if len(res.ArchivedIDs) > 0 {
						fmt.Printf("Archived %s\n", strings.Join(res.ArchivedIDs, ", "))
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&keep, "keep-losers", false, "Leave the other entries' workspaces open")
	return cmd
}
