//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

func newWorkspaceArchiveCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "archive-check <workspace-id>",
		Short: "List the gitignored files that archiving a workspace with --remove-worktree would lose",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.InspectWorkspaceArchive(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					files := res.LocalFiles
					for _, p := range files.Unsaved {
						fmt.Println(p)
					}
					if more := files.Total - len(files.Unsaved); more > 0 {
						fmt.Printf("and %d more\n", more)
					}
					switch {
					case files.Unknown:
						fmt.Println("The check was cut short, so more files may be at risk")
					case files.Total == 0:
						fmt.Println("No local files would be lost")
					}
				})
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

// workspaceRestacks collects the restack cards of the workspace's agents, which is where the daemon reports how a restack ended.
func workspaceRestacks(ctx context.Context, cl *client.Client, workspaceID string) ([]protocol.Restack, error) {
	agents, err := cl.ListAgents(ctx, workspaceID, true)
	if err != nil {
		return nil, err
	}
	var out []protocol.Restack
	for _, a := range agents {
		var after int64
		for {
			page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{AgentID: a.ID, AfterSequence: after, Limit: 1000})
			if err != nil {
				return nil, err
			}
			for _, row := range page.Rows {
				if r := row.Item.Restack; row.Item.Type == protocol.TimelineRestack && r != nil && r.WorkspaceID == workspaceID {
					out = append(out, *r)
				}
			}
			if !page.HasMore || len(page.Rows) == 0 {
				break
			}
			after = page.Rows[len(page.Rows)-1].Sequence
		}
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
}

// keptBranches lists the branches the recorded cleanup runs kept that still exist.
func keptBranches(ctx context.Context, cl *client.Client) ([]keptBranch, error) {
	rep, err := cl.WorkspaceCleanupReport(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := cl.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for _, p := range projects {
		paths[p.ID] = p.Path
	}
	out := []keptBranch{}
	seen := map[string]bool{}
	for _, run := range rep.Runs {
		for _, row := range run.KeptBranches() {
			if seen[row.WorkspaceID] {
				continue
			}
			seen[row.WorkspaceID] = true
			if dir := paths[row.ProjectID]; dir != "" {
				if check, err := cl.ValidateBranch(ctx, dir, row.BranchKept); err == nil && check.Error == "" && (!check.Exists || check.IsRemote) {
					continue
				}
			}
			out = append(out, keptBranch{WorkspaceID: row.WorkspaceID, Title: row.Title, Branch: row.BranchKept, Reason: row.BranchError})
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
						rows[i] = []string{b.WorkspaceID, b.Branch, cmdutil.OrDash(b.Title), cmdutil.OrDash(cmdutil.OneLine(b.Reason, 100))}
					}
					cmdutil.PrintTable([]string{"WORKSPACE", "BRANCH", "TITLE", "REASON"}, rows)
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
			for _, id := range args {
				found := false
				for _, b := range kept {
					if b.WorkspaceID == id {
						refs = append(refs, protocol.WorkspaceCleanupBranchRef{WorkspaceID: id, Branch: b.Branch})
						names = append(names, b.Branch)
						found = true
					}
				}
				if !found {
					return fmt.Errorf("no cleanup kept a branch of %s (see kaji workspace cleanup kept-branches)", id)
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
						fmt.Printf("Deleted %s\n", r.Branch)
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
