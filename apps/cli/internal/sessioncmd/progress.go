//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionProgressCmd is kaji session progress, with which a session without the Kaji tools reports how its work goes.
func newSessionProgressCmd() *cobra.Command {
	var (
		session, activity, step, pr, summary string
		needs                                []string
		percent, passed, failed, skipped     int
		noNeeds                              bool
	)
	cmd := &cobra.Command{
		Use:   "progress [phase]",
		Short: "Report how a session's work goes, or show the last report",
		Long: "Tell whoever manages the work how a session gets on: its phase, what it does now, how far it is, what it needs from a person, its pull request and its test results. A session runs this for itself; sessions with the Kaji tools use report_progress. What is left out stays as it was. Without a phase and flags the last report is shown.\n\n" +
			"Phases: investigating, implementing, testing, waiting (for something that ends by itself, such as CI), blocked (cannot go on until somebody helps) and done.",
		Example: "  kaji session progress implementing --activity \"Writing the login redirect\" --step 2/5\n" +
			"  kaji session progress blocked --need \"credentials: a key for the staging API, to run the tests\"\n" +
			"  kaji session progress testing --tests-passed 120 --tests-failed 2 --tests-summary \"two login tests fail\"\n" +
			"  kaji session progress done --pr https://github.com/acme/widgets/pull/12",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: protocol.SessionPhases,
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			report := protocol.SessionProgressReport{Activity: activity, PullRequest: pr}
			if len(args) > 0 {
				report.Phase = args[0]
			}
			if f.Changed("percent") {
				report.Percent = &percent
			}
			if step != "" {
				if n, err := fmt.Sscanf(step, "%d/%d", &report.Step, &report.Steps); err != nil || n != 2 || fmt.Sprintf("%d/%d", report.Step, report.Steps) != step {
					return errors.New("--step takes the steps done and all steps, such as 2/5")
				}
			}
			switch {
			case noNeeds && len(needs) > 0:
				return errors.New("--need and --no-needs exclude each other")
			case noNeeds:
				report.Needs = []protocol.SessionNeed{}
			}
			for _, n := range needs {
				kind, text, ok := strings.Cut(n, ":")
				if !ok {
					return fmt.Errorf("--need takes KIND: TEXT, where the kind is %s", strings.Join(protocol.SessionNeedKinds, ", "))
				}
				report.Needs = append(report.Needs, protocol.SessionNeed{Kind: kind, Text: text})
			}
			if f.Changed("tests-passed") || f.Changed("tests-failed") || f.Changed("tests-skipped") || summary != "" {
				report.Tests = &protocol.SessionTestResults{Passed: passed, Failed: failed, Skipped: skipped, Summary: summary}
			}
			show := len(args) == 0 && onlyTargetFlags(cmd)
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if session == "" && cmdutil.AmbientTargetsDaemon() {
					session = strings.TrimSpace(os.Getenv("KAJI_SESSION_ID"))
				}
				if session == "" {
					return errors.New("--session is required outside a Kaji session (KAJI_SESSION_ID is not set)")
				}
				snap, err := cmdutil.ResolveSession(ctx, cl, session)
				if err != nil {
					return err
				}
				if !show {
					report.SessionID = snap.ID
					if snap, err = cl.ReportSessionProgress(ctx, report); err != nil {
						return err
					}
				}
				cmdutil.PrintOutput(snap.Progress, func() { fmt.Println(progressLine(snap.Progress)) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	cmdutil.SessionFlag(cmd, &session, "Session the report is about (default: $KAJI_SESSION_ID)")
	f.StringVar(&activity, "activity", "", "What the session does right now, in one line")
	f.IntVar(&percent, "percent", 0, "How much of the work is done, 0 to 100")
	f.StringVar(&step, "step", "", "Steps done of all steps, such as 2/5")
	f.StringArrayVar(&needs, "need", nil, "What it needs from a person as KIND: TEXT, where the kind is input, approval, credentials or decision (repeatable; replaces the last list)")
	f.BoolVar(&noNeeds, "no-needs", false, "It needs nothing any more")
	f.StringVar(&pr, "pr", "", "URL of the pull request it opened")
	f.IntVar(&passed, "tests-passed", 0, "Tests that passed in the last run")
	f.IntVar(&failed, "tests-failed", 0, "Tests that failed in the last run")
	f.IntVar(&skipped, "tests-skipped", 0, "Tests that were skipped in the last run")
	f.StringVar(&summary, "tests-summary", "", "What was run, or what fails, in one line")
	return cmd
}

// onlyTargetFlags reports whether the command was given nothing to report, only flags that say about whom, where and how.
func onlyTargetFlags(cmd *cobra.Command) bool {
	for _, name := range []string{"activity", "percent", "step", "need", "no-needs", "pr", "tests-passed", "tests-failed", "tests-skipped", "tests-summary"} {
		if cmd.Flags().Changed(name) {
			return false
		}
	}
	return true
}

func progressLine(p *protocol.SessionProgress) string {
	if p == nil {
		return "No progress was reported."
	}
	r := protocol.ControlSessionReport{Phase: p.Phase}
	r.Activity, r.Percent, r.Step, r.Steps = p.Now()
	parts := []string{cmdutil.OrDash(p.Phase)}
	if how := r.ProgressText(); how != "" {
		parts = append(parts, how)
	}
	line := strings.Join(parts, ", ")
	if r.Activity != "" {
		line += ": " + r.Activity
	}
	for _, n := range p.Needs {
		line += fmt.Sprintf("\nNeeds %s: %s", n.Kind, n.Text)
	}
	if p.PullRequest != "" {
		line += "\nPull request: " + p.PullRequest
	}
	if p.Tests != nil {
		line += "\nTests: " + p.Tests.Plain()
	}
	return line
}
