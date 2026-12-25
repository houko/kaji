//go:build !js

package gitcmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// worktreeRemoveTimeout bounds a command that removes a worktree. The daemon gives git ten minutes, and its answer has to arrive.
const worktreeRemoveTimeout = 11 * time.Minute

// worktreeArg is the worktree a command names, as the daemon needs it. A relative path starts here, so it becomes absolute, while the name or branch of a worktree stays as typed.
func worktreeArg(arg string) (string, error) {
	path := filepath.ToSlash(arg)
	if path == "." || path == ".." || strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../") {
		return cmdutil.WorkingDir(arg)
	}
	if _, err := os.Lstat(filepath.Join(arg, ".git")); err == nil && arg != "" {
		// On another computer this is a name, whatever this one has under it.
		if dir, err := cmdutil.WorkingDir(arg); err == nil {
			return dir, nil
		}
	}
	return arg, nil
}

func NewWorktreeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "worktree", Short: "Manage git worktrees"}
	var cwd, branch, base, mode, newBranch string
	var prNumber int
	var force bool

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List git worktrees",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorktrees(ctx, cwd)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, w := range list {
					fmt.Printf("%-24s %s\n", w.Branch, w.Path)
				}
			})
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")

	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new git worktree (honoring .worktreeinclude)",
		Long:  "Create a git worktree. Without --mode, --branch is created off --base (or reused when it exists). --mode branch-off creates --new-branch off --base (or off --pr-number's head); --mode checkout-branch checks out --branch, fetching it from its remote when it only exists there; --mode checkout-pr checks out pull request --pr-number, forks included, on a local branch that --new-branch can name.",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), prNumber); err != nil {
				return err
			}
			req, err := worktreeCreateRequest(cwd, mode, branch, newBranch, base, prNumber)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.WorktreeTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.CreateWorktreeWithOptions(ctx, req)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				fmt.Println(res.Path)
				if res.UntrustedSource != nil {
					fmt.Printf("Setup hooks skipped: PR #%d comes from %s\n", res.UntrustedSource.Number, res.UntrustedSource.HeadRepository)
				}
			})
			return nil
		},
	}
	createCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	createCmd.Flags().StringVar(&mode, "mode", "", "branch-off, checkout-branch, or checkout-pr")
	createCmd.Flags().StringVar(&branch, "branch", "", "Branch to create (no --mode) or check out (checkout-branch)")
	createCmd.Flags().StringVar(&newBranch, "new-branch", "", "Branch to create (branch-off), or a name for the checked-out branch (checkout-pr)")
	createCmd.Flags().StringVar(&base, "base", "", "Base branch")
	createCmd.Flags().IntVar(&prNumber, "pr-number", 0, "Pull request number (checkout-pr, or branch-off from its head)")

	archiveCmd := &cobra.Command{
		Use:   "archive <name>",
		Short: "Remove a worktree's directory and keep its branch",
		Long:  "Archive a worktree by path, directory name, or branch. Its branch is kept; a worktree with uncommitted changes, with gitignored files the main checkout has no copy of (an edited .env), or with commits that no branch or tag holds, is refused unless --force. Workspaces on the worktree are archived too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			name, err := worktreeArg(args[0])
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), worktreeRemoveTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: cwd, Name: name, Force: force})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				if res.Branch == "" {
					fmt.Printf("Archived %s\n", res.Path)
					return
				}
				fmt.Printf("Archived %s (branch %s kept)\n", res.Path, res.Branch)
			})
			return nil
		},
	}
	archiveCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	archiveCmd.Flags().BoolVar(&force, "force", false, "Archive even with uncommitted changes, commits on no branch or local files at risk, discarding them")

	rmCmd := &cobra.Command{
		Use:   "rm <worktree-dir>",
		Short: "Remove a git worktree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			name, err := worktreeArg(args[0])
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), worktreeRemoveTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.RemoveWorktree(ctx, cwd, name, force); err != nil {
				return err
			}
			cmdutil.PrintDone("removed", args[0], "Removed worktree "+args[0])
			return nil
		},
	}
	rmCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	rmCmd.Flags().BoolVar(&force, "force", false, "Force removal")

	cmd.AddCommand(lsCmd, createCmd, archiveCmd, rmCmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}
