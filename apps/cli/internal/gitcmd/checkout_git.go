//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxCommitPage is the most commits the daemon returns at once; it cuts a larger request down to that.
const maxCommitPage = 500

// addCheckoutGitCommands adds the everyday git steps of the app's Git pane to `kaji checkout`.
func addCheckoutGitCommands(cmd *cobra.Command, cwd *string) {
	cmd.AddCommand(
		newCheckoutStatusCmd(cwd),
		newCheckoutLogCmd(cwd),
		newCheckoutBranchesCmd(cwd),
		newCheckoutRepositoriesCmd(cwd),
		newCheckoutCheckBranchCmd(cwd),
		newCheckoutSwitchCmd(cwd),
		newCheckoutPathsCmd(cwd, "stage", "staged", "Stage", "every change", (*client.Client).StageFiles),
		newCheckoutPathsCmd(cwd, "unstage", "unstaged", "Unstage", "every staged change", (*client.Client).UnstageFiles),
		newCheckoutDiscardCmd(cwd),
		newCheckoutCommitCmd(cwd),
		newCheckoutPushCmd(cwd),
		newCheckoutPullCmd(cwd),
		newCheckoutFetchCmd(cwd),
		newCheckoutStashCmd(cwd),
	)
}

func newCheckoutStatusCmd(cwd *string) *cobra.Command {
	var base string
	var fetch bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the branch, how far it is ahead and behind, its changes, conflicts and pull request",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if fetch {
					res, err := cl.FetchUpstream(ctx, *cwd)
					if err != nil {
						return err
					}
					if res.Skipped == protocol.FetchSkippedRecent {
						fmt.Fprintln(os.Stderr, fetchedRecently)
					}
				}
				st, err := cl.CheckoutStatus(ctx, *cwd, base)
				if err != nil {
					return err
				}
				if !st.IsGitRepo {
					return notARepo(*cwd)
				}
				cmdutil.PrintOutput(st, func() { printCheckoutStatus(st) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&base, "base", "", baseFlagHelp)
	cmd.Flags().BoolVar(&fetch, "fetch", false, "Fetch the upstream branch first, so the count behind is current (at most every five minutes)")
	return cmd
}

const fetchedRecently = "Not fetched: the last fetch is less than five minutes old"

func notARepo(dir string) error { return fmt.Errorf("%s is not a git repository", dir) }

func printCheckoutStatus(st protocol.CheckoutStatus) {
	fmt.Printf("Branch:    %s (base %s)\n", st.Branch, cmdutil.OrDash(st.BaseBranch))
	if st.Upstream == "" {
		fmt.Println("Upstream:  none")
	} else {
		fmt.Printf("Upstream:  %s, %d ahead, %d behind\n", st.Upstream, st.Ahead, st.Behind)
	}
	if st.Unmerged > 0 {
		fmt.Printf("Unmerged:  %d commits not in %s\n", st.Unmerged, st.BaseBranch)
	}
	if st.Dirty {
		fmt.Printf("Changes:   %d staged, %d modified, %d untracked (+%d -%d)\n", st.StagedCount, st.ModifiedCount, st.Untracked, st.Additions, st.Deletions)
	} else if len(st.ConflictFiles) == 0 {
		fmt.Println("Changes:   none")
	}
	if len(st.ConflictFiles) > 0 {
		op := ""
		if st.Operation != "" {
			op = " (" + string(st.Operation) + " in progress)"
		}
		fmt.Printf("Conflicts: %s%s\n", strings.Join(st.ConflictFiles, ", "), op)
	}
	if pr := st.PullRequest; pr != nil {
		fmt.Printf("%s %s: %s\n           %s\n", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.State, pr.Title, pr.URL)
	}
	if problem := forgeProblem(st.Forge); problem != "" {
		fmt.Printf("Forge:     %s\n", problem)
	}
}

func newCheckoutLogCmd(cwd *string) *cobra.Command {
	var limit, skip int
	var all bool
	cmd := &cobra.Command{
		Use:   "log",
		Short: "List commits, newest first, a page at a time (--all for every local and remote branch)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 1 || limit > maxCommitPage {
				return fmt.Errorf("--limit must be between 1 and %d", maxCommitPage)
			}
			if skip < 0 {
				return errors.New("--skip must not be negative")
			}
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				commits, err := cl.CheckoutCommits(ctx, protocol.CheckoutCommitsRequest{Cwd: *cwd, Limit: limit, Skip: skip, AllBranches: all})
				if err != nil {
					return err
				}
				if len(commits) == 0 && skip == 0 {
					// The daemon answers a directory outside git with no commits too.
					return notARepo(*cwd)
				}
				cmdutil.PrintOutput(commits, func() {
					rows := make([][]string, len(commits))
					for i, c := range commits {
						subject := c.Subject
						if refs := commitRefs(c); refs != "" {
							subject = "(" + refs + ") " + subject
						}
						rows[i] = []string{c.ShortHash, c.Timestamp.Local().Format("2006-01-02 15:04"), c.Author, subject}
					}
					cmdutil.PrintTable([]string{"COMMIT", "DATE", "AUTHOR", "SUBJECT"}, rows)
					if len(commits) == limit {
						fmt.Fprintf(os.Stderr, "older commits: --skip %d\n", skip+limit)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 30, fmt.Sprintf("Commits to list (up to %d)", maxCommitPage))
	cmd.Flags().IntVar(&skip, "skip", 0, "Newest commits to leave out, for the next page")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "Commits of every local and remote branch, not only the checked-out one")
	return cmd
}

// commitRefs names the branches, remote branches and tags on a commit, telling them apart as git log does.
func commitRefs(c protocol.GitCommit) string {
	if len(c.RefList) == 0 {
		return strings.Join(c.Refs, ", ")
	}
	names := make([]string, len(c.RefList))
	for i, r := range c.RefList {
		names[i] = r.Name
		switch {
		case r.Kind == protocol.GitRefTag:
			names[i] = "tag: " + r.Name
		case r.Kind == protocol.GitRefRemote:
			names[i] = "remote: " + r.Name
		case r.Current && r.Kind == protocol.GitRefBranch:
			names[i] = "HEAD -> " + r.Name
		}
	}
	return strings.Join(names, ", ")
}

func newCheckoutBranchesCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "branches",
		Short: "List the local branches",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.CheckoutBranches(ctx, *cwd)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					for _, b := range list {
						fmt.Println(b)
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutCheckBranchCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "check-branch <name>",
		Short: "Check that a branch name is valid and whether it exists locally or on origin",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ValidateBranch(ctx, *cwd, args[0])
				if err != nil {
					return err
				}
				if res.Error != "" {
					return errors.New(res.Error)
				}
				cmdutil.PrintOutput(res, func() {
					switch {
					case !res.Exists:
						fmt.Printf("%s is free\n", args[0])
					case res.IsRemote:
						fmt.Printf("%s exists on origin only\n", res.ResolvedRef)
					default:
						fmt.Printf("%s exists\n", res.ResolvedRef)
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutSwitchCmd(cwd *string) *cobra.Command {
	var create bool
	cmd := &cobra.Command{
		Use:   "switch <branch>",
		Short: "Switch to a branch, or create it from the current commit with --create",
		Long:  "Switch to a branch, or create it from the current commit with --create. A branch that only a remote has is named without the remote, and a local branch that follows it is made. - is the branch that was checked out before.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.SwitchBranch(ctx, *cwd, args[0], create); err != nil {
					return err
				}
				branch := args[0]
				if branch == "-" {
					if st, err := cl.CheckoutStatus(ctx, *cwd, ""); err == nil && st.Branch != "" {
						branch = st.Branch
					}
				}
				cmdutil.PrintOutputIDs(map[string]any{"action": "switched", "branch": branch, "created": create}, []string{branch}, func() { fmt.Printf("Switched to %s\n", branch) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&create, "create", "c", false, "Create the branch")
	return cmd
}

// pathsOrAll requires a command on files to name them or to say --all, so that a forgotten argument does not act on everything.
func pathsOrAll(args []string, all bool) error {
	if all == (len(args) > 0) {
		return errors.New("name the files, or pass --all alone")
	}
	for _, p := range args {
		if strings.TrimSpace(p) == "" {
			return errors.New("a file name is empty")
		}
	}
	return nil
}

func newCheckoutPathsCmd(cwd *string, name, done, verb, everything string, run func(*client.Client, context.Context, string, []string) error) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   name + " [path...]",
		Short: fmt.Sprintf("%s files, relative to the checkout, or %s with --all", verb, everything),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := pathsOrAll(args, all); err != nil {
				return err
			}
			return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := run(cl, ctx, *cwd, args); err != nil {
					return err
				}
				return printChangeCounts(ctx, cl, *cwd, done)
			})
		},
	}
	cmd.Flags().BoolVarP(&all, "all", "a", false, verb+" "+everything)
	return cmd
}

// printChangeCounts reports an action on files with the checkout's change counts after it.
func printChangeCounts(ctx context.Context, cl *client.Client, cwd, action string) error {
	st, err := cl.CheckoutStatus(ctx, cwd, "")
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(map[string]any{"action": action, "staged": st.StagedCount, "modified": st.ModifiedCount, "untracked": st.Untracked}, func() {
		fmt.Printf("%s%s; now %d staged, %d modified, %d untracked\n", strings.ToUpper(action[:1]), action[1:], st.StagedCount, st.ModifiedCount, st.Untracked)
	})
	return nil
}

func newCheckoutDiscardCmd(cwd *string) *cobra.Command {
	var all, yes bool
	cmd := &cobra.Command{
		Use:   "discard [path...]",
		Short: "Throw away unstaged changes and delete untracked files, after a confirmation",
		Long:  "Throw away the unstaged changes of the named files and folders, or of every file below the checkout path with --all, and delete the untracked ones. What is staged stays. A name that matches nothing stops it before anything is discarded. This cannot be undone; `kaji checkout stash push` keeps the changes instead.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := pathsOrAll(args, all); err != nil {
				return err
			}
			if !yes {
				dir, err := cmdutil.WorkingDir(*cwd)
				if err != nil {
					return err
				}
				what := "the unstaged changes of " + strings.Join(args, ", ")
				if all {
					what = "every unstaged change and untracked file"
				}
				if !cmdutil.Confirm(fmt.Sprintf("Discard %s in %s? This cannot be undone.", what, dir)) {
					return errors.New("discard canceled")
				}
			}
			return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DiscardFiles(ctx, *cwd, args); err != nil {
					return err
				}
				return printChangeCounts(ctx, cl, *cwd, "discarded")
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Discard every unstaged change and untracked file")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Discard without asking for confirmation")
	return cmd
}

func newCheckoutCommitCmd(cwd *string) *cobra.Command {
	var message string
	var all, generate bool
	cmd := &cobra.Command{
		Use:   "commit",
		Short: "Commit the staged changes",
		RunE: func(cmd *cobra.Command, args []string) error {
			if generate == (strings.TrimSpace(message) != "") {
				return errors.New("pass either --message, or --generate to have the metadata generation model write it")
			}
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if all {
					if err := cl.StageFiles(ctx, *cwd, nil); err != nil {
						return err
					}
				}
				if generate {
					// The daemon would commit a stock message where the model fails, so the message is asked for here.
					staged, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: *cwd, Mode: protocol.DiffModeStaged})
					if err != nil {
						return err
					}
					if staged.Problem != "" {
						return errors.New(staged.Problem)
					}
					if len(staged.Files) == 0 {
						return errors.New("nothing staged to commit")
					}
					if message, err = cl.GenerateCommitMessage(ctx, *cwd); err != nil {
						return fmt.Errorf("nothing committed, the message could not be generated: %w", err)
					}
				}
				if err := cl.Commit(ctx, *cwd, message); err != nil {
					return describeCheckoutError(err)
				}
				commits, err := cl.CheckoutCommits(ctx, protocol.CheckoutCommitsRequest{Cwd: *cwd, Limit: 1})
				if err != nil || len(commits) == 0 {
					cmdutil.PrintDone("committed", "", "Committed")
					return nil
				}
				cmdutil.PrintOutputIDs(commits[0], []string{commits[0].Hash}, func() { fmt.Printf("Committed %s %s\n", commits[0].ShortHash, commits[0].Subject) })
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "Commit message")
	cmd.Flags().BoolVar(&generate, "generate", false, "Write the message from the staged changes with the metadata generation model")
	cmd.Flags().BoolVarP(&all, "all", "a", false, "Stage every change first, untracked files too")
	return cmd
}

func newCheckoutPushCmd(cwd *string) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Push the current branch, setting its upstream on origin when it has none",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				push := cl.Push
				if force {
					push = cl.ForcePush
				}
				if err := push(ctx, *cwd); err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("pushed", "", "Pushed the current branch")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force-with-lease", false, "Replace the remote branch after a rewrite, unless it has commits this checkout has not fetched")
	return cmd
}

func newCheckoutPullCmd(cwd *string) *cobra.Command {
	var rebase bool
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Fast-forward the current branch to its upstream, or replay local commits onto it with --rebase",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				pull := cl.Pull
				if rebase {
					pull = cl.PullRebase
				}
				if err := pull(ctx, *cwd); err != nil {
					return describeCheckoutError(err)
				}
				cmdutil.PrintDone("pulled", "", "Pulled from the upstream branch")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&rebase, "rebase", false, "Replay local commits onto the upstream branch")
	return cmd
}

func newCheckoutFetchCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "fetch",
		Short: "Fetch the branch the current one pulls from (at most every five minutes) and report whether it moved",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.FetchUpstream(ctx, *cwd)
				if err != nil {
					return err
				}
				if res.Skipped == protocol.FetchSkippedNotGitRepo {
					return notARepo(*cwd)
				}
				cmdutil.PrintOutput(res, func() {
					switch {
					case res.Moved:
						fmt.Println("The upstream branch moved")
					case res.Skipped == protocol.FetchSkippedRecent:
						fmt.Println(fetchedRecently)
					case res.Skipped == protocol.FetchSkippedNoUpstream:
						fmt.Println("Nothing to fetch: the current branch has no upstream branch on a remote")
					case res.Skipped == protocol.FetchSkippedDetached:
						fmt.Println("Nothing to fetch: no branch is checked out")
					default:
						fmt.Println("Nothing new upstream")
					}
				})
				return nil
			})
		},
	}
}

func newCheckoutStashCmd(cwd *string) *cobra.Command {
	cmd := &cobra.Command{Use: "stash", Short: "Set uncommitted changes aside and bring them back"}
	action := func(use, short string) *cobra.Command {
		var message string
		c := &cobra.Command{
			Use:   use,
			Short: short,
			RunE: func(cmd *cobra.Command, args []string) error {
				return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
					out, err := cl.Stash(ctx, *cwd, use, message)
					if err != nil {
						return describeCheckoutError(err)
					}
					out = strings.TrimSpace(out)
					cmdutil.PrintOutput(map[string]string{"output": out}, func() {
						if out != "" {
							fmt.Println(out)
						}
					})
					return nil
				})
			},
		}
		if use == "push" {
			c.Flags().StringVarP(&message, "message", "m", "", "Describe the stash")
		}
		return c
	}
	cmd.AddCommand(
		action("push", "Stash every uncommitted change, untracked files too"),
		action("pop", "Apply the newest stash made on this branch and drop it"),
		action("list", "List the stashes"),
	)
	return cmd
}
