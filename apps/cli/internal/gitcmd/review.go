//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// reviewPollInterval is how often `kaji review --wait` checks on the reviewer.
const reviewPollInterval = 2 * time.Second

// reviewResult is what `kaji review` prints: the run and, once it finished, its findings.
type reviewResult struct {
	Run      protocol.ReviewRun    `json:"run"`
	Attached bool                  `json:"attached,omitempty"`
	Findings []protocol.ReviewNote `json:"findings,omitempty"`
}

// NewReviewCmd starts a review session: a separate reviewer that applies the repository's checks to a session's changes and leaves its findings as review notes.
func NewReviewCmd() *cobra.Command {
	var workspaceID, sessionID, scope, focus, waitTimeout string
	var checks []string
	var wait bool
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Review a session's changes with a separate review session and the repository's checks; --wait prints the findings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			timeout, err := cmdutil.ParseDurationFlag("--wait-timeout", waitTimeout)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if sessionID == "" {
				sessionID = cmdutil.ResolveCallerSessionID(ctx, cl)
			}
			if sessionID == "" {
				return errors.New("pass --session ID, the session whose changes to review")
			}
			res, err := cl.RunReview(ctx, protocol.ReviewRunRequest{WorkspaceID: workspaceID, SessionID: sessionID, Scope: protocol.ReviewScope(scope), Checks: checks, Focus: focus})
			if err != nil {
				return err
			}
			out := reviewResult{Run: res.Run, Attached: res.Attached}
			if wait {
				if out.Run, err = waitForReview(ctx, cl, res.Run); err != nil {
					return err
				}
				if out.Findings, err = reviewFindings(ctx, cl, out.Run); err != nil {
					return err
				}
			}
			cmdutil.PrintOutput(out, func() { printReview(out, wait) })
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&workspaceID, "workspace", "", "Workspace of the session (checked against the session's own)")
	cmdutil.SessionFlag(cmd, &sessionID, "Session whose changes to review (default: the session running this command)")
	f.StringVar(&scope, "scope", "", "Changes to review: branch (default), working_tree or turn:<turnId>")
	f.StringArrayVar(&checks, "check", nil, "Review check to apply, repeatable (default: every check that covers the changed files)")
	f.StringVar(&focus, "focus", "", "Extra guidance for the reviewer")
	f.BoolVar(&wait, "wait", false, "Wait for the reviewer's verdict and print its findings")
	f.StringVar(&waitTimeout, "wait-timeout", "", "Maximum time to wait (e.g. 10m). Default: no limit")
	cmd.AddCommand(newReviewChecksCmd())
	return cmd
}

func newReviewChecksCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:   "checks",
		Short: "List the review checks a workspace's reviews apply: built-in, .agents/checks, .kaji/checks and kaji.yaml",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if workspaceID == "" && cmdutil.AmbientTargetsDaemon() {
				workspaceID = strings.TrimSpace(os.Getenv("KAJI_WORKSPACE_ID"))
			}
			if workspaceID == "" {
				return errors.New("pass --workspace ID")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ReviewChecks(ctx, workspaceID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					rows := make([][]string, len(resp.Checks))
					for i, c := range resp.Checks {
						globs := strings.Join(c.Globs, ",")
						if globs == "" {
							globs = "*"
						}
						rows[i] = []string{c.Name, string(c.Severity), globs, c.Source, c.Description}
					}
					cmdutil.PrintTable([]string{"NAME", "SEVERITY", "FILES", "SOURCE", "DESCRIPTION"}, rows)
					if resp.RepoError != "" {
						fmt.Fprintln(os.Stderr, "Some repository checks were skipped:", resp.RepoError)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Workspace whose checks to list (default: $KAJI_WORKSPACE_ID)")
	return cmd
}

// waitForReview polls the run until its reviewer finished.
func waitForReview(ctx context.Context, cl *client.Client, run protocol.ReviewRun) (protocol.ReviewRun, error) {
	t := time.NewTicker(reviewPollInterval)
	defer t.Stop()
	for !run.Finished() {
		select {
		case <-ctx.Done():
			return run, fmt.Errorf("review %s is still running: %w", run.ID, ctx.Err())
		case <-t.C:
		}
		runs, err := cl.ListReviews(ctx, run.WorkspaceID)
		if err != nil {
			return run, err
		}
		for _, r := range runs {
			if r.ID == run.ID {
				run = r
			}
		}
	}
	return run, nil
}

// reviewFindings returns the notes the run's reviewer wrote.
func reviewFindings(ctx context.Context, cl *client.Client, run protocol.ReviewRun) ([]protocol.ReviewNote, error) {
	update, err := cl.ListReviewNotes(ctx, run.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var out []protocol.ReviewNote
	for _, n := range update.Notes {
		if n.ReviewID == run.ID {
			out = append(out, n)
		}
	}
	return out, nil
}

func printReview(out reviewResult, waited bool) {
	run := out.Run
	verb := "Started"
	if out.Attached {
		verb = "Joined"
	}
	if !waited {
		fmt.Printf("%s review %s of session %s (reviewer %s, scope %s)\n", verb, run.ID, run.SessionID, run.ReviewerSessionID, run.Scope)
		return
	}
	switch run.Status {
	case protocol.ReviewStatusStopped:
		fmt.Printf("Review %s: the reviewer stopped without a verdict, %d findings\n", run.ID, run.Findings.Total)
	default:
		fmt.Printf("Review %s: %s, %d findings (%d errors, %d warnings, %d info)\n", run.ID, run.Verdict, run.Findings.Total, run.Findings.Errors, run.Findings.Warnings, run.Findings.Infos)
	}
	if run.Summary != "" {
		fmt.Println(run.Summary)
	}
	for _, n := range out.Findings {
		loc := fmt.Sprintf("%s:%d", n.File, n.StartLine+1)
		if n.EndLine > n.StartLine {
			loc = fmt.Sprintf("%s:%d-%d", n.File, n.StartLine+1, n.EndLine+1)
		}
		if n.OnOldSide() {
			loc += " (removed)"
		}
		check := ""
		if n.Check != "" {
			check = " " + n.Check
		}
		fmt.Printf("\n%s [%s%s]\n%s\n", loc, n.Severity, check, n.Body)
	}
}
