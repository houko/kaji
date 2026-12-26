//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeProblem says why the forge's CLI on the daemon's computer cannot act for the user, or is empty.
func forgeProblem(info *protocol.ForgeInfo) string {
	if info == nil {
		return ""
	}
	def := protocol.LookupForgeDefinition(info.ID)
	switch {
	case !info.CLIInstalled:
		return fmt.Sprintf("%s is not installed on the daemon's computer; install it and sign in with: %s", def.CLI, def.SignInCommandFor(info.Host))
	case info.NeedsSignIn():
		return fmt.Sprintf("%s is not signed in to %s; sign in with: %s", def.CLI, info.Host, def.SignInCommandFor(info.Host))
	}
	return ""
}

// forgeReady fails with the reason when the forge's CLI is missing or signed out, before anything is generated or half done.
func forgeReady(ctx context.Context, cl *client.Client, cwd string) error {
	info, err := cl.ForgeInfo(ctx, cwd)
	if err != nil {
		return err
	}
	if problem := forgeProblem(info); problem != "" {
		return errors.New(problem)
	}
	return nil
}

func printAutoMerge(enabled bool) {
	if enabled {
		cmdutil.PrintDone("enabled", "", "Auto-merge is on")
	} else {
		cmdutil.PrintDone("disabled", "", "Auto-merge is off")
	}
}

// bodyFlags holds the --body and --body-file flags of a command that sends text.
type bodyFlags struct{ text, file string }

func (b *bodyFlags) register(cmd *cobra.Command, what string) {
	cmd.Flags().StringVar(&b.text, "body", "", what)
	cmd.Flags().StringVar(&b.file, "body-file", "", "Read the text from a file, or - for standard input")
	cmd.MarkFlagsMutuallyExclusive("body", "body-file")
}

func (b *bodyFlags) read(cmd *cobra.Command) (string, error) {
	if b.file == "" {
		return b.text, nil
	}
	var data []byte
	var err error
	if b.file == "-" {
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(b.file)
	}
	if err != nil {
		return "", fmt.Errorf("read --body-file: %w", err)
	}
	return string(data), nil
}

// prNumber reads a required pull request number.
func prNumber(arg string) (int, error) { return optionalPRNumber([]string{arg}) }

func newPRCreateCmd() *cobra.Command {
	var cwd, title, base string
	var body bodyFlags
	var draft, generate bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Open a pull request for the current branch, which has to be pushed first",
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := body.read(cmd)
			if err != nil {
				return err
			}
			if !generate && (strings.TrimSpace(title) == "" || strings.TrimSpace(text) == "") {
				return errors.New("pass --title and --body, or --generate to have the metadata generation model write what is missing")
			}
			return withCheckoutClient(&cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if strings.TrimSpace(title) == "" || strings.TrimSpace(text) == "" {
					// The daemon would publish stock text where the model fails, so the text is asked for here.
					gen, err := cl.GeneratePullRequestText(ctx, cwd, base)
					if err != nil {
						return fmt.Errorf("no pull request opened, its text could not be generated: %w", err)
					}
					if strings.TrimSpace(title) == "" {
						title = gen.Title
					}
					if strings.TrimSpace(text) == "" {
						text = gen.Body
					}
				}
				pr, err := cl.CreatePR(ctx, cwd, title, text, base, draft, "")
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(pr, func() {
					fmt.Printf("%s: %s\n%s\n", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title, pr.URL)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&cwd, "cwd", "", "Repository path (default: current directory)")
	f.StringVar(&title, "title", "", "Title")
	body.register(cmd, "Description")
	f.StringVar(&base, "base", "", "Branch to merge into (default: the repository's default branch)")
	f.BoolVar(&draft, "draft", false, "Open it as a draft")
	f.BoolVar(&generate, "generate", false, "Write a missing title or description with the metadata generation model")
	return cmd
}

func newPRReplyCmd() *cobra.Command {
	var cwd string
	var body bodyFlags
	cmd := &cobra.Command{
		Use:   "reply <number> <thread-id>",
		Short: "Reply to a review thread, by the thread ID that kaji pr timeline prints",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := prNumber(args[0])
			if err != nil {
				return err
			}
			text, err := body.read(cmd)
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) == "" {
				return errors.New("the reply is empty, pass --body or --body-file")
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.ReplyToPRThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: cwd, Number: n, ThreadID: args[1], Body: text}); err != nil {
					return err
				}
				cmdutil.PrintDone("replied", args[1], "Replied to thread "+args[1])
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "Repository path (default: current directory)")
	body.register(cmd, "Reply")
	return cmd
}

func newPRResolveCmd() *cobra.Command {
	var cwd string
	var reopen bool
	cmd := &cobra.Command{
		Use:   "resolve <number> <thread-id>",
		Short: "Resolve a review thread, or reopen it with --reopen",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := prNumber(args[0])
			if err != nil {
				return err
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				if err := cl.SetPRThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: cwd, Number: n, ThreadID: args[1], Resolved: !reopen}); err != nil {
					return err
				}
				if reopen {
					cmdutil.PrintDone("reopened", args[1], "Reopened thread "+args[1])
				} else {
					cmdutil.PrintDone("resolved", args[1], "Resolved thread "+args[1])
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "Repository path (default: current directory)")
	cmd.Flags().BoolVar(&reopen, "reopen", false, "Reopen the thread")
	return cmd
}

func newPRReviewCmd() *cobra.Command {
	var cwd, head string
	var body bodyFlags
	var approve, requestChanges, comment bool
	var inline []string
	cmd := &cobra.Command{
		Use:     "review <number>",
		Short:   "Submit a review: --approve, --request-changes or --comment, with optional inline comments",
		Example: "  kaji pr review 12 --approve\n  kaji pr review 12 --request-changes --body \"See the comments\" --inline \"main.go:42=Close the file\" --inline \"main.go:50-53=Handle the error\"",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := prNumber(args[0])
			if err != nil {
				return err
			}
			text, err := body.read(cmd)
			if err != nil {
				return err
			}
			req := protocol.ForgePRReviewRequest{Number: n, Body: text, Event: protocol.PRReviewComment, ExpectedHeadSHA: head}
			switch {
			case approve:
				req.Event = protocol.PRReviewApprove
			case requestChanges:
				req.Event = protocol.PRReviewRequestChanges
			}
			for _, s := range inline {
				loc, note, ok := strings.Cut(s, "=")
				if !ok || strings.TrimSpace(note) == "" {
					return fmt.Errorf("--inline %q: expected path:line=text", s)
				}
				path, start, end, err := parseLocation(loc)
				if err != nil {
					return fmt.Errorf("--inline %q: %w", s, err)
				}
				c := protocol.ForgePRReviewComment{Path: path, Line: end, Body: note}
				if start < end {
					c.StartLine = start
				}
				req.Comments = append(req.Comments, c)
			}
			return withCheckoutClient(&cwd, time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := forgeReady(ctx, cl, cwd); err != nil {
					return err
				}
				req.Cwd = cwd
				if err := cl.SubmitPRReview(ctx, req); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": "reviewed", "number": n, "event": req.Event, "comments": len(req.Comments)}, func() {
					fmt.Printf("Reviewed #%d: %s, %d inline comments\n", n, req.Event, len(req.Comments))
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&cwd, "cwd", "", "Repository path (default: current directory)")
	f.BoolVar(&approve, "approve", false, "Approve the pull request")
	f.BoolVar(&requestChanges, "request-changes", false, "Request changes; needs a summary")
	f.BoolVar(&comment, "comment", false, "Comment without a verdict; needs a summary or an inline comment")
	cmd.MarkFlagsMutuallyExclusive("approve", "request-changes", "comment")
	cmd.MarkFlagsOneRequired("approve", "request-changes", "comment")
	body.register(cmd, "Summary")
	f.StringArrayVar(&inline, "inline", nil, "Inline comment on the new side as path:line=text or path:start-end=text, lines from 1 (repeatable)")
	f.StringVar(&head, "head", "", "Commit you read; the review is refused when the pull request moved on from it")
	return cmd
}

// parseLocation splits path:line or path:start-end, with lines counted from 1.
func parseLocation(s string) (path string, start, end int, err error) {
	bad := fmt.Errorf("%q is not path:line or path:start-end", s)
	i := strings.LastIndex(s, ":")
	if i <= 0 {
		return "", 0, 0, bad
	}
	from, to, isRange := strings.Cut(s[i+1:], "-")
	if start, err = strconv.Atoi(from); err != nil {
		return "", 0, 0, bad
	}
	end = start
	if isRange {
		if end, err = strconv.Atoi(to); err != nil {
			return "", 0, 0, bad
		}
	}
	if start < 1 || end < start {
		return "", 0, 0, bad
	}
	return s[:i], start, end, nil
}

func newPRRefsCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:   "refs",
		Short: "List the pull requests sessions created or mentioned, with their state, checks and what needs attention",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				id := ""
				if sessionID != "" {
					ag, err := cmdutil.ResolveSession(ctx, cl, sessionID)
					if err != nil {
						return err
					}
					id = ag.ID
				}
				refs, err := cl.ListSessionPRRefs(ctx, id)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(refs, func() {
					rows := make([][]string, len(refs))
					for i, r := range refs {
						state, checks := "-", "-"
						if r.Status != nil {
							state, checks = cmdutil.OrDash(r.Status.State), cmdutil.OrDash(r.Status.ChecksState)
						}
						rows[i] = []string{r.SessionID, r.Origin, r.Label(), state, checks, cmdutil.OrDash(prRefNote(r)), r.URL}
					}
					cmdutil.PrintTable([]string{"SESSION", "ORIGIN", "PULL REQUEST", "STATE", "CHECKS", "NOTE", "URL"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "Only this session's pull requests")
	return cmd
}

// prRefNote says what a session's pull request needs, or why its state could not be read.
func prRefNote(r protocol.SessionPRRef) string {
	if r.Failure != "" {
		note := strings.ReplaceAll(r.Failure, "_", " ")
		if r.FailureDetail != "" {
			note += ": " + cmdutil.OneLine(r.FailureDetail, 80)
		}
		return note
	}
	if r.Status == nil {
		return ""
	}
	var parts []string
	if r.Status.HasConflict() {
		parts = append(parts, "merge conflict")
	} else if r.Status.BehindBase() {
		parts = append(parts, "behind its base")
	}
	if n := r.Status.UnresolvedThreads; n > 0 {
		parts = append(parts, fmt.Sprintf("%d unresolved threads", n))
	}
	if r.Status.ReviewDecision != "" {
		parts = append(parts, strings.ToLower(strings.ReplaceAll(r.Status.ReviewDecision, "_", " ")))
	}
	return strings.Join(parts, ", ")
}

func newForgeShowCmd(cwd *string) *cobra.Command {
	var issue bool
	cmd := &cobra.Command{
		Use:   "show <number>",
		Short: "Show a pull/merge request with its description, or an issue with --issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := prNumber(args[0])
			if err != nil {
				return err
			}
			kind := protocol.ForgeItemChangeRequest
			if issue {
				kind = protocol.ForgeItemIssue
			}
			return withCheckoutClient(cwd, 30*time.Second, func(ctx context.Context, cl *client.Client) error {
				it, err := cl.GetForgeItem(ctx, *cwd, kind, n)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(it, func() {
					fmt.Printf("%s %s: %s\n%s\n", protocol.ForgeItemLabel(it.Forge, it.Kind, it.Number), it.State, it.Title, it.URL)
					if it.HeadBranch != "" {
						fmt.Printf("%s -> %s\n", it.HeadBranch, it.BaseBranch)
					}
					if len(it.Labels) > 0 {
						fmt.Println("Labels:", strings.Join(it.Labels, ", "))
					}
					if body := strings.TrimSpace(it.Body); body != "" {
						fmt.Printf("\n%s\n", body)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&issue, "issue", false, "The number is an issue's")
	return cmd
}

func newForgeAccountsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accounts",
		Short: "Show whether gh is installed on the daemon's computer and which GitHub hosts it is signed in to",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				acc, err := cl.GitHubAccounts(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(acc, func() {
					if !acc.CLIInstalled {
						fmt.Println("gh is not installed on the daemon's computer")
						return
					}
					def := protocol.LookupForgeDefinition("github")
					rows := make([][]string, len(acc.Accounts))
					for i, a := range acc.Accounts {
						state := "unknown"
						if a.SignedIn != nil {
							state = "signed in"
							if !*a.SignedIn {
								state = "signed out, sign in with: " + def.SignInCommandFor(a.Host)
							}
						}
						rows[i] = []string{a.Host, state}
					}
					cmdutil.PrintTable([]string{"HOST", "STATE"}, rows)
				})
				return nil
			})
		},
	}
}

func newForgeReposCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "repos <query>",
		Short: "Search GitHub repositories to clone with kaji clone",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("the query is empty")
			}
			// The daemon answers a limit outside this range with its default.
			if limit < 1 || limit > 30 {
				return errors.New("--limit must be between 1 and 30")
			}
			return cmdutil.WithClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				repos, err := cl.SearchGitHubRepos(ctx, args[0], limit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(repos, func() {
					rows := make([][]string, len(repos))
					for i, r := range repos {
						visibility := "public"
						if r.Private {
							visibility = "private"
						}
						rows[i] = []string{r.FullName, visibility, strconv.Itoa(r.Stars), cmdutil.OneLine(r.Description, 80)}
					}
					cmdutil.PrintTable([]string{"REPOSITORY", "VISIBILITY", "STARS", "DESCRIPTION"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 15, "Maximum results (up to 30)")
	return cmd
}
