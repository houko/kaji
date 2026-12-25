package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// worktreeCreateRequest maps `kaji worktree create` flags onto a worktree request, following Paseo's create-input.ts modes.
func worktreeCreateRequest(cwd, mode, branch, newBranch, base string, prNumber int) (protocol.WorktreeCreateRequest, error) {
	req := protocol.WorktreeCreateRequest{RepoRoot: cwd}
	var prSource *protocol.ChangeRequestCheckoutSource
	if prNumber > 0 {
		prSource = &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: prNumber}
	}
	switch mode {
	case "":
		if prSource != nil {
			return req, errors.New("--pr-number needs --mode checkout-pr or branch-off")
		}
		if newBranch != "" {
			return req, errors.New("--new-branch needs --mode branch-off or checkout-pr; without --mode, --branch names the branch to create")
		}
		req.Branch, req.BaseBranch = branch, base
	case "branch-off":
		if newBranch == "" {
			return req, errors.New("--new-branch is required for --mode branch-off")
		}
		if branch != "" {
			return req, errors.New("--branch is not used with --mode branch-off")
		}
		if base != "" && prSource != nil {
			return req, errors.New("--base is not used with --pr-number, whose head the branch starts from")
		}
		req.Action, req.Branch, req.RefName, req.CheckoutSource = protocol.WorktreeActionBranchOff, newBranch, base, prSource
	case "checkout-branch":
		if branch == "" {
			return req, errors.New("--branch is required for --mode checkout-branch")
		}
		if newBranch != "" || base != "" || prSource != nil {
			return req, errors.New("--new-branch, --base and --pr-number are not used with --mode checkout-branch")
		}
		req.Action, req.RefName = protocol.WorktreeActionCheckout, branch
	case "checkout-pr":
		if prSource == nil {
			return req, errors.New("--pr-number is required for --mode checkout-pr")
		}
		if branch != "" || base != "" {
			return req, errors.New("--branch and --base are not used with --mode checkout-pr; --new-branch names its local branch")
		}
		req.Action, req.Branch, req.CheckoutSource = protocol.WorktreeActionCheckout, newBranch, prSource
	default:
		return req, fmt.Errorf("invalid --mode %q: expected branch-off, checkout-branch, or checkout-pr", mode)
	}
	return req, nil
}

func NewPRCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "pr", Short: "Work with pull requests: check out, watch, and read activity"}
	var cwd, sessionID, provider, prompt string
	var branchOff bool

	withClient := func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl)
	}

	checkoutCmd := &cobra.Command{
		Use:   "checkout <number>",
		Short: "Create a worktree workspace from a pull request (forks included)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid pull request number %q", args[0])
			}
			dir, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			action := protocol.WorktreeActionCheckout
			if branchOff {
				action = protocol.WorktreeActionBranchOff
			}
			req := protocol.CreateWorkspaceRequest{
				Cwd:            dir,
				Title:          fmt.Sprintf("PR #%d", n),
				CreateWorktree: true,
				WorktreeAction: action,
				CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: n},
			}
			if strings.TrimSpace(prompt) != "" {
				req.InitialPrompt = prompt
				req.InitialSession = &protocol.SessionConfig{Provider: provider}
			}
			return withClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				if req.InitialSession != nil {
					p, err := cmdutil.FindProvider(ctx, cl, provider)
					if err != nil {
						return err
					}
					if err := cmdutil.CheckProviderReady(p); err != nil {
						return err
					}
					req.InitialSession.Provider = p.Provider
				}
				resp, err := cl.CreateWorkspace(ctx, req)
				if err != nil {
					return err
				}
				ws := resp.Workspace
				cmdutil.PrintOutput(resp, func() {
					fmt.Printf("Workspace %s on %s at %s\n", ws.ID, ws.Branch, ws.Cwd)
				})
				cmdutil.WarnUntrusted(ws)
				return nil
			})
		},
	}
	checkoutCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")
	checkoutCmd.Flags().BoolVar(&branchOff, "branch-off", false, "Start a new branch from the PR head instead of checking the PR out")
	checkoutCmd.Flags().StringVar(&prompt, "prompt", "", "Start a session in the new workspace with this prompt")
	checkoutCmd.Flags().StringVar(&provider, "provider", "claude", "Agent provider for --prompt")

	trustCmd := &cobra.Command{
		Use:   "trust <workspace-id>",
		Short: "Allow setup hooks and scripts in a workspace checked out from a fork's pull request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.TrustWorkspace(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("Trusted workspace %s\n", ws.ID) })
				return nil
			})
		},
	}

	timelineCmd := &cobra.Command{
		Use:   "timeline [number]",
		Short: "Show a pull request's reviews, comments and review threads",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n := 0
			if len(args) == 1 {
				v, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
				if err != nil || v <= 0 {
					return fmt.Errorf("invalid pull request number %q", args[0])
				}
				n = v
			}
			dir, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				tl, err := cl.PRTimeline(ctx, dir, n)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(tl, func() { printPRTimeline(tl) })
				return nil
			})
		},
	}
	timelineCmd.Flags().StringVar(&cwd, "cwd", "", "Repository path")

	watchCmd := &cobra.Command{
		Use:   "watch <url>",
		Short: "Make a session watch a pull request for CI, review and comment activity",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionID == "" {
				return errors.New("--session is required")
			}
			return withClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.SubscribeChangeRequest(ctx, sessionID, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					if res.Subscribed {
						fmt.Printf("Watching %s (%s, checks %s)\n", res.URL, res.State, res.ChecksState)
					} else {
						fmt.Printf("Not watching %s: it is %s\n", res.URL, res.State)
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(watchCmd, &sessionID, "Session that receives the updates")

	unwatchCmd := &cobra.Command{
		Use:   "unwatch <url>",
		Short: "Stop a session's watch of a pull request",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionID == "" {
				return errors.New("--session is required")
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.UnsubscribeChangeRequest(ctx, sessionID, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					if res.Removed {
						fmt.Printf("Stopped watching %s\n", res.URL)
					} else {
						fmt.Printf("%s was not watched\n", res.URL)
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(unwatchCmd, &sessionID, "Session whose watch to stop")

	watchesCmd := &cobra.Command{
		Use:   "watches",
		Short: "List pull request watches",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListChangeRequestWatches(ctx, sessionID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					for _, w := range list {
						fmt.Printf("%-14s %-32s %-7s checks=%s\n", w.SessionID, w.Description, w.State, w.ChecksState)
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(watchesCmd, &sessionID, "Only this session's watches")

	cmd.AddCommand(checkoutCmd, trustCmd, timelineCmd, watchCmd, unwatchCmd, watchesCmd)
	cmd.AddCommand(newPRCreateCmd(), newPRReplyCmd(), newPRResolveCmd(), newPRReviewCmd(), newPRRefsCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func printPRTimeline(tl protocol.PRTimeline) {
	fmt.Printf("PR #%d", tl.Number)
	if tl.ReviewDecision != "" {
		fmt.Printf(" (%s)", tl.ReviewDecision)
	}
	fmt.Println()
	printItem := func(indent string, it protocol.PRTimelineItem) {
		head := it.Author
		if it.ReviewState != "" {
			head += " " + it.ReviewState
		}
		fmt.Printf("%s%s  %s\n", indent, head, it.CreatedAt.Local().Format("2006-01-02 15:04"))
		for _, line := range strings.Split(strings.TrimSpace(it.Body), "\n") {
			if line != "" {
				fmt.Printf("%s  %s\n", indent, line)
			}
		}
	}
	printThread := func(indent string, th protocol.PRThread) {
		loc := th.Path
		if th.Line > 0 {
			loc += ":" + strconv.Itoa(th.Line)
		}
		state := "unresolved"
		if th.IsResolved {
			state = "resolved"
		}
		if th.IsOutdated {
			state += ", outdated"
		}
		fmt.Printf("%s%s [%s] thread %s\n", indent, loc, state, th.ID)
		for _, c := range th.Comments {
			printItem(indent+"  ", c)
		}
	}
	for _, e := range protocol.BuildPRTimeline(tl.Items) {
		switch e.Kind {
		case "review":
			printItem("", *e.Item)
			for _, th := range e.Threads {
				printThread("  ", th)
			}
		case "thread":
			printThread("", *e.Thread)
		default:
			printItem("", *e.Item)
		}
	}
}
