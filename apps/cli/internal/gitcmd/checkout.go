package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// changeTimeout bounds a command that has git change the checkout. The daemon gives git two minutes, and its answer has to arrive.
const changeTimeout = 3 * time.Minute

// withCheckoutClient dials the daemon for one checkout command, resolving --cwd to the working directory when empty.
func withCheckoutClient(cwd *string, timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	dir, err := checkoutDir(*cwd)
	if err != nil {
		return err
	}
	*cwd = dir
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// checkoutDir is the --cwd of a command as the daemon needs it: the working directory when empty, and a relative path made absolute, since the daemon runs elsewhere. A path that does not exist here names a directory on the daemon's computer and stays as given.
func checkoutDir(dir string) (string, error) {
	if dir == "" || cmdutil.FlagOn != "" {
		return cmdutil.WorkingDir(dir)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		if _, err := os.Stat(abs); err == nil {
			return abs, nil
		}
	}
	return dir, nil
}

// describeCheckoutError adds the conflicting files of a MERGE_CONFLICT, or what a hook or the remote printed, to its message.
func describeCheckoutError(err error) error {
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) && len(ce.ConflictFiles) > 0 {
		return fmt.Errorf("%s (%s): %s", ce.Message, ce.Code, strings.Join(ce.ConflictFiles, ", "))
	}
	if ce != nil && ce.Output != "" {
		return fmt.Errorf("%s (%s)\n%s", ce.Message, ce.Code, ce.Output)
	}
	return err
}

const baseFlagHelp = "Base branch (default: the workspace's base branch, else the repository's default branch)"

func NewCheckoutCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "checkout", Short: "Merge, diff and pull request operations on a git checkout"}
	var cwd string
	cmd.PersistentFlags().StringVar(&cwd, "cwd", "", "Checkout path (default: current directory)")

	var base string
	var squash, requireClean bool
	mergeCmd := &cobra.Command{
		Use:   "merge",
		Short: "Merge the current branch into its base branch locally",
		Long:  "Merge the current branch into its base branch locally, in the worktree that has the base branch checked out, or in this one, which then returns to its branch. It is refused while a merge, rebase or cherry-pick is unfinished there or tracked files have uncommitted changes, and a merge that fails is undone; what was edited in its files meanwhile is kept. A merge that has begun ends in the daemon, also when this command is interrupted.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, cmdutil.MergeTimeout, func(ctx context.Context, cl *client.Client) error {
				req := protocol.MergeToBaseRequest{Cwd: cwd, BaseRef: base, RequireCleanTarget: requireClean, Strategy: protocol.MergeMethodMerge}
				if squash {
					req.Strategy = protocol.MergeMethodSquash
				}
				res, err := cl.MergeToBase(ctx, req)
				if err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintOutput(res, func() { fmt.Printf("Merged into %s in %s\n", res.BaseBranch, res.OperationCwd) })
				return nil
			})
		},
	}
	mergeCmd.Flags().StringVar(&base, "base", "", baseFlagHelp)
	mergeCmd.Flags().BoolVar(&squash, "squash", false, "Squash the branch into one commit on the base")
	mergeCmd.Flags().BoolVar(&requireClean, "require-clean", false, "Refuse to merge while this checkout has uncommitted changes or untracked files")

	var fromBase string
	var allowDirty bool
	mergeFromBaseCmd := &cobra.Command{
		Use:   "merge-from-base",
		Short: "Merge the base branch into the current branch",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, cmdutil.MergeTimeout, func(ctx context.Context, cl *client.Client) error {
				clean := !allowDirty
				if err := cl.MergeFromBase(ctx, protocol.MergeFromBaseRequest{Cwd: cwd, BaseRef: fromBase, RequireCleanTarget: &clean}); err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("merged", "", "Merged base branch")
				return nil
			})
		},
	}
	mergeFromBaseCmd.Flags().StringVar(&fromBase, "base", "", baseFlagHelp)
	mergeFromBaseCmd.Flags().BoolVar(&allowDirty, "allow-dirty", false, "Merge even with uncommitted changes")

	renameCmd := &cobra.Command{
		Use:   "rename-branch <name>",
		Short: "Rename the checked-out branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.RenameBranch(ctx, cwd, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": "renamed", "branch": b}, func() { fmt.Println(b) })
				return nil
			})
		},
	}

	var mode, diffBase, diffFrom, diffTo string
	var ignoreWS, loadAll, patches bool
	var diffPaths []string
	diffCmd := &cobra.Command{
		Use:   "diff",
		Short: "Show changed files (modes: working_tree, staged, branch_base, all, turn)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: protocol.CheckoutDiffMode(mode), BaseRef: diffBase, IgnoreWhitespace: ignoreWS, FromRef: diffFrom, ToRef: diffTo, Paths: diffPaths, LoadGenerated: loadAll})
				if err != nil {
					return err
				}
				if resp.Error != nil {
					return resp.Error
				}
				if resp.Problem != "" {
					return errors.New(resp.Problem)
				}
				cmdutil.PrintOutput(resp, func() {
					if patches {
						printDiffPatches(resp.Files)
						return
					}
					printDiffFiles(resp.Files, resp.Truncated)
				})
				return nil
			})
		},
	}
	diffCmd.Flags().StringVar(&mode, "mode", string(protocol.DiffModeWorkingTree), "Compare mode")
	diffCmd.Flags().StringVar(&diffBase, "base", "", "Base branch for branch_base and all (default: the workspace's base branch, else the repository's default branch)")
	diffCmd.Flags().BoolVarP(&ignoreWS, "ignore-whitespace", "w", false, "Ignore whitespace-only changes")
	diffCmd.Flags().StringVar(&diffFrom, "from", "", "Start checkpoint of a turn diff")
	diffCmd.Flags().StringVar(&diffTo, "to", "", "End checkpoint of a turn diff (the working tree when empty)")

	diffCmd.Flags().StringArrayVar(&diffPaths, "path", nil, "Only this file, relative to the repository root (repeatable)")
	diffCmd.Flags().BoolVar(&loadAll, "load", false, "With --path, load files the diff leaves out as generated or past its size cap")
	diffCmd.Flags().BoolVar(&patches, "patch", false, "Print the patches instead of the list of files")

	var commitPath string
	showCmd := &cobra.Command{
		Use:   "show <sha>",
		Short: "Show the patch a commit introduced",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				var resp protocol.CommitDiffResponse
				var err error
				if commitPath != "" {
					resp, err = cl.CommitFileDiff(ctx, cwd, args[0], commitPath, "")
				} else {
					resp, err = cl.CommitDiff(ctx, cwd, args[0])
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() { fmt.Print(resp.Patch) })
				return nil
			})
		},
	}
	showCmd.Flags().StringVar(&commitPath, "path", "", "Only this file")

	var method string
	prMergeCmd := &cobra.Command{
		Use:   "pr-merge [number]",
		Short: "Merge the pull request (squash, merge or rebase)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalPRNumber(args)
			if err != nil {
				return err
			}
			return withCheckoutClient(&cwd, 2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.MergePRWithMethod(ctx, cwd, n, method); err != nil {
					return err
				}
				cmdutil.PrintDone("merged", "", "Merged pull request")
				return nil
			})
		},
	}
	prMergeCmd.Flags().StringVar(&method, "method", protocol.MergeMethodSquash, "Merge method: squash, merge or rebase")

	var autoMethod string
	autoMergeCmd := &cobra.Command{
		Use:   "auto-merge <on|off> [number]",
		Short: "Enable or disable pull request auto-merge",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			enabled := args[0] == "on"
			if !enabled && args[0] != "off" {
				return fmt.Errorf("expected on or off, got %q", args[0])
			}
			n, err := optionalPRNumber(args[1:])
			if err != nil {
				return err
			}
			m := autoMethod
			if !enabled {
				m = ""
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.SetPRAutoMerge(ctx, cwd, n, enabled, m); err != nil {
					return err
				}
				printAutoMerge(enabled)
				return nil
			})
		},
	}
	autoMergeCmd.Flags().StringVar(&autoMethod, "method", protocol.MergeMethodSquash, "Merge method when enabling: squash, merge or rebase")

	checkCmd := &cobra.Command{
		Use:   "check-logs <details-url>",
		Short: "Show failed jobs and log tails of a CI check",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				d, err := cl.CheckDetails(ctx, protocol.CheckDetailsRequest{Cwd: cwd, URL: args[0]})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(d, func() {
					fmt.Printf("%s  %s %s\n", d.Name, d.Status, d.Conclusion)
					for _, j := range d.FailedJobs {
						fmt.Printf("\n== %s (%s)\n%s\n", j.Name, j.Conclusion, j.LogTail)
					}
				})
				return nil
			})
		},
	}

	timelineCmd := &cobra.Command{
		Use:   "pr-timeline <number>",
		Short: "Show reviews and comments of a pull request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := optionalPRNumber(args)
			if err != nil {
				return err
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				tl, err := cl.PullRequestTimeline(ctx, cwd, n)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(tl, func() {
					for _, it := range tl.Items {
						fmt.Printf("%s  %-8s %-18s %s\n", it.CreatedAt.Format(time.RFC3339), it.Kind, it.Author+" "+it.State, cmdutil.FirstLine(it.Body))
					}
				})
				return nil
			})
		},
	}

	cmd.AddCommand(mergeCmd, mergeFromBaseCmd, renameCmd, diffCmd, showCmd, prMergeCmd, autoMergeCmd, checkCmd, timelineCmd)
	addCheckoutGitCommands(cmd, &cwd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func optionalPRNumber(args []string) (int, error) {
	if len(args) == 0 {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid pull request number %q", args[0])
	}
	return n, nil
}

func printDiffFiles(files []protocol.CheckoutDiffFile, truncated bool) {
	for _, f := range files {
		path := f.Path
		if f.OldPath != "" && f.OldPath != f.Path {
			path = f.OldPath + " -> " + f.Path
		}
		note := diffFileNote(f)
		if f.Staged {
			note = " (staged)" + note
		}
		fmt.Printf("%-10s +%-5d -%-5d %s%s\n", f.Status, f.Additions, f.Deletions, path, note)
	}
	if truncated {
		fmt.Println("(diff size cap reached; later files list stats only)")
	}
}

// diffFileNote says why a file's contents are missing or matter less, or is empty.
func diffFileNote(f protocol.CheckoutDiffFile) string {
	generated := "generated"
	if f.GeneratedReason != "" {
		generated += ": " + f.GeneratedReason
	}
	switch {
	case f.Binary:
		return " (binary)"
	case f.TooLarge:
		return " (too large)"
	case f.Deferred && f.Generated:
		return " (" + generated + ", not loaded)"
	case f.Deferred:
		return " (not loaded)"
	case f.Generated:
		return " (" + generated + ")"
	}
	return ""
}

func printDiffPatches(files []protocol.CheckoutDiffFile) {
	for _, f := range files {
		switch {
		case f.Patch != "":
			fmt.Print(f.Patch)
			if !strings.HasSuffix(f.Patch, "\n") {
				fmt.Println()
			}
		case f.Status == "untracked" && f.NewContent != "":
			fmt.Printf("untracked file %s\n", f.Path)
			for _, line := range strings.Split(strings.TrimSuffix(f.NewContent, "\n"), "\n") {
				fmt.Println("+" + line)
			}
		default:
			fmt.Printf("%s file %s%s\n", f.Status, f.Path, diffFileNote(f))
		}
	}
}
