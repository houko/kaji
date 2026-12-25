//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newWorkspaceBaseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "base <workspace-id> <branch>",
		Short: "Change the branch a workspace is compared with and merged into",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.SetWorkspaceBaseBranch(ctx, args[0], args[1])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("%s is now based on %s\n", ws.ID, ws.BaseBranch) })
				return nil
			})
		},
	}
}

func newWorkspaceRestacksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restacks <workspace-id>",
		Short: "List a workspace's finished restacks, and the files a rewrite changed when it did not keep the final tree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				if _, err := cmdutil.FindWorkspace(ctx, cl, args[0]); err != nil {
					return err
				}
				list, err := workspaceRestacks(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, r := range list {
						files := make([]string, len(r.Files))
						for j, f := range r.Files {
							files[j] = f.Path
						}
						rows[i] = []string{r.ID, string(r.Status), r.Branch, fmt.Sprintf("%d -> %d", r.OldCommits, r.NewCommits), cmdutil.OrDash(strings.Join(files, ", "))}
					}
					cmdutil.PrintTable([]string{"RESTACK", "STATUS", "BRANCH", "COMMITS", "CHANGED FILES"}, rows)
				})
				return nil
			})
		},
	}
}

// workspaceRestacks collects the restack cards of the workspace's sessions, which is where the daemon reports how a restack ended.
func workspaceRestacks(ctx context.Context, cl *client.Client, workspaceID string) ([]protocol.Restack, error) {
	sessions, err := cl.ListSessions(ctx, workspaceID, true)
	if err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	fetchOne := func(ctx context.Context, sessionID string) ([]protocol.Restack, error) {
		var items []protocol.Restack
		var after int64
		for {
			page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, AfterSequence: after, Limit: 1000})
			if err != nil {
				return nil, err
			}
			for _, row := range page.Rows {
				if r := row.Item.Restack; row.Item.Type == protocol.TimelineRestack && r != nil && r.WorkspaceID == workspaceID {
					items = append(items, *r)
				}
			}
			if !page.HasMore || len(page.Rows) == 0 {
				break
			}
			after = page.Rows[len(page.Rows)-1].Sequence
		}
		return items, nil
	}
	if len(sessions) == 1 {
		return fetchOne(ctx, sessions[0].ID)
	}
	perSession := make([][]protocol.Restack, len(sessions))
	errCh := make(chan error, 1)
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := min(len(sessions), 8)
	jobs := make(chan int, len(sessions))
	for i := range sessions {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if fetchCtx.Err() != nil {
					return
				}
				items, ferr := fetchOne(fetchCtx, sessions[idx].ID)
				if ferr != nil {
					select {
					case errCh <- ferr:
					default:
					}
					cancel()
					return
				}
				perSession[idx] = items
			}
		}()
	}
	wg.Wait()
	select {
	case ferr := <-errCh:
		return nil, ferr
	default:
	}
	var out []protocol.Restack
	for _, items := range perSession {
		out = append(out, items...)
	}
	return out, nil
}

func newWorkspaceRestackResolveCmd() *cobra.Command {
	var reset, keep, yes bool
	cmd := &cobra.Command{
		Use:   "restack-resolve <restack-id>",
		Short: "Settle a restack that changed the final tree: --reset the branch to its old commits, or --keep the rewrite",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action := protocol.RestackActionKeep
			if reset {
				action = protocol.RestackActionReset
			}
			// The confirmation waits for a person, so the connection is opened after it.
			if reset && !yes && !cmdutil.Confirm(fmt.Sprintf("Reset the branch of %s to its commits from before the rewrite?", args[0])) {
				return errors.New("reset canceled")
			}
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				r, err := cl.ResolveRestack(ctx, protocol.WorkspaceRestackResolveRequest{RestackID: args[0], Action: action})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(r, func() {
					if reset {
						fmt.Printf("Reset %s to %s\n", r.Branch, cmdutil.ShortRev(r.OldHead))
					} else {
						fmt.Printf("Kept the rewrite of %s; the old commits stay at %s\n", r.Branch, r.BackupRef)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&reset, "reset", false, "Go back to the commits from before the rewrite")
	cmd.Flags().BoolVar(&keep, "keep", false, "Keep the rewritten commits")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Reset without asking for confirmation")
	cmd.MarkFlagsMutuallyExclusive("reset", "keep")
	cmd.MarkFlagsOneRequired("reset", "keep")
	return cmd
}

// keptBranch is a branch a cleanup left behind, with git's reason.
type keptBranch struct {
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title,omitempty"`
	Branch      string `json:"branch"`
	Reason      string `json:"reason,omitempty"`
	Commit      string `json:"commit,omitempty"`
}

// keptBranches lists the branches the recorded cleanup runs kept that are still there as they were: not deleted, moved or in use by their restored workspace since.
func keptBranches(ctx context.Context, cl *client.Client) ([]keptBranch, error) {
	var (
		rep      protocol.WorkspaceCleanupReport
		active   []protocol.Workspace
		projects []protocol.Project
		repErr   error
		actErr   error
		projErr  error
		wg       sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		rep, repErr = cl.WorkspaceCleanupReport(ctx)
	}()
	go func() {
		defer wg.Done()
		active, actErr = cl.ListWorkspaces(ctx, false)
	}()
	go func() {
		defer wg.Done()
		projects, projErr = cl.ListProjects(ctx)
	}()
	wg.Wait()
	if repErr != nil {
		return nil, repErr
	}
	if actErr != nil {
		return nil, actErr
	}
	if projErr != nil {
		return nil, projErr
	}

	paths := make(map[string]string, len(projects))
	for _, p := range projects {
		paths[p.ID] = p.Path
	}
	seen := make(map[string]bool, len(active))
	for _, ws := range active {
		seen[ws.ID] = true
	}
	type candidate struct {
		row protocol.WorkspaceCleanupRunRow
		dir string
	}
	var cands []candidate
	for _, run := range rep.Runs {
		for _, row := range run.KeptBranches() {
			if seen[row.WorkspaceID] {
				continue
			}
			seen[row.WorkspaceID] = true
			cands = append(cands, candidate{row: row, dir: paths[row.ProjectID]})
		}
	}
	if len(cands) == 0 {
		return []keptBranch{}, nil
	}
	results := make([]keptBranch, len(cands))
	keep := make([]bool, len(cands))
	workers := min(len(cands), 8)
	jobs := make(chan int, len(cands))
	for i := range cands {
		jobs <- i
	}
	close(jobs)
	var checkWG sync.WaitGroup
	for w := 0; w < workers; w++ {
		checkWG.Add(1)
		go func() {
			defer checkWG.Done()
			for idx := range jobs {
				c := cands[idx]
				commit := c.row.BranchCommit
				if c.dir != "" {
					if check, err := cl.ValidateBranch(ctx, c.dir, c.row.BranchKept); err == nil && check.Error == "" {
						if !check.Exists || check.IsRemote || (commit != "" && check.Commit != commit) {
							continue
						}
						commit = check.Commit
					}
				}
				results[idx] = keptBranch{WorkspaceID: c.row.WorkspaceID, Title: c.row.Title, Branch: c.row.BranchKept, Reason: c.row.BranchError, Commit: commit}
				keep[idx] = true
			}
		}()
	}
	checkWG.Wait()
	out := make([]keptBranch, 0, len(cands))
	for i, ok := range keep {
		if ok {
			out = append(out, results[i])
		}
	}
	return out, nil
}

func newCleanupKeptBranchesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "kept-branches",
		Short: "List the branches cleanup runs kept because git did not consider them merged",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				list, err := keptBranches(ctx, cl)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, b := range list {
						rows[i] = []string{b.WorkspaceID, b.Branch, cmdutil.OrDash(cmdutil.ShortRev(b.Commit)), cmdutil.OrDash(b.Title), cmdutil.OrDash(cmdutil.OneLine(b.Reason, 100))}
					}
					cmdutil.PrintTable([]string{"WORKSPACE", "BRANCH", "COMMIT", "TITLE", "REASON"}, rows)
				})
				return nil
			})
		},
	}
}

func newCleanupDeleteBranchesCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete-branches <workspace-id>...",
		Short: "Delete the kept branches of cleaned-up workspaces with their unmerged commits, after a confirmation",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			kept, err := keptBranches(ctx, cl)
			if err != nil {
				return err
			}
			var refs []protocol.WorkspaceCleanupBranchRef
			var names []string
			slices.Sort(args)
			for _, id := range slices.Compact(args) {
				found := false
				for _, b := range kept {
					if b.WorkspaceID == id {
						refs = append(refs, protocol.WorkspaceCleanupBranchRef{WorkspaceID: id, Branch: b.Branch})
						names = append(names, fmt.Sprintf("%s (%s)", b.Branch, cmdutil.OrDash(cmdutil.ShortRev(b.Commit))))
						found = true
					}
				}
				if !found {
					return fmt.Errorf("no cleanup kept a branch of %s, or it has moved, was deleted or is in use again (see kaji workspace cleanup kept-branches%s)", id, cmdutil.OnArg())
				}
			}
			if !yes && !cmdutil.Confirm(fmt.Sprintf("Delete %s with commits that are not merged?", strings.Join(names, ", "))) {
				return errors.New("delete canceled")
			}
			resp, err := cl.DeleteKeptBranches(ctx, refs)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(resp.Results, func() {
				for _, r := range resp.Results {
					if r.Deleted {
						fmt.Printf("Deleted %s (was %s)\n", r.Branch, cmdutil.OrDash(cmdutil.ShortRev(r.Commit)))
					}
				}
			})
			var failed []string
			for _, r := range resp.Results {
				if !r.Deleted {
					failed = append(failed, r.Branch+": "+r.Error)
				}
			}
			if len(failed) > 0 {
				return errors.New(strings.Join(failed, "\n"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Delete without asking for confirmation")
	return cmd
}
