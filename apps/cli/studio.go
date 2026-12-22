//go:build !js

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newStudioCmd() *cobra.Command {
	root := &cobra.Command{Use: "studio", Short: "Run the Studio company: assignments, staff, limits and reports"}
	var o server.StudioDelivery
	var interactive bool
	deliver := &cobra.Command{
		Use: "deliver", Args: cobra.NoArgs,
		Short: "Spend ChatGPT subscription turns on one new Git project and export a local ZIP",
		Long:  "Run a single eight-stage company cycle in a new temporary Git repository. Uses the signed-in Codex subscription. The trusted check runs in a local shell against generated files. Paused work keeps its private .studio directory. Resume only your own trusted output with the same check and an explicit turn policy. Share only release.zip. No existing daemon, publication or follow-up cycle is needed.",
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, key := range []string{"KAJI_METADATA_GENERATION", "KAJI_PROVIDER_CATALOG_REFRESH"} {
				if err := os.Setenv(key, "manual"); err != nil {
					return err
				}
			}
			for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID"} {
				if err := os.Unsetenv(key); err != nil {
					return err
				}
			}
			dir, err := filepath.Abs(o.Output)
			if err != nil {
				return err
			}
			o.Output = dir
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer cancel()
			if interactive {
				o.Review = deliveryReviewer(cmd.InOrStdin(), cmd.ErrOrStderr())
			}
			result, err := server.DeliverStudio(ctx, o, func(format string, args ...any) {
				if !cmdutil.FlagQuiet {
					fmt.Fprintf(cmd.ErrOrStderr(), format+"\n", args...)
				}
			})
			if err != nil {
				if result.State == "paused" {
					cmd.SilenceUsage = true
					if !cmdutil.FlagQuiet {
						fmt.Fprintf(cmd.ErrOrStderr(), "Inspect saved progress with kaji studio status --output %q.\n", o.Output)
					}
				}
				return err
			}
			cmdutil.PrintOutput(result, func() {
				if result.Preflight {
					fmt.Fprintln(cmd.OutOrStdout(), "Preflight passed. Subscription login, new Git project and isolated daemon ready. No turns used.")
					return
				}
				fmt.Fprintln(cmd.OutOrStdout(), result.Package.Path)
				if !cmdutil.FlagQuiet {
					fmt.Fprintf(cmd.OutOrStdout(), "%d stages, %s, strategy %s\n", len(result.Stages), deliveryTurns(result), result.Strategy.Action)
				}
			})
			return nil
		},
	}
	flags := deliver.Flags()
	flags.StringVar(&o.Output, "output", "", "Delivery directory (must be new unless resuming)")
	flags.StringVar(&o.Objective, "objective", "", "Business objective")
	flags.StringVar(&o.Brief, "brief", "", "Local project scope and constraints")
	flags.StringVar(&o.Criteria, "criteria", "", "Acceptance criteria")
	flags.StringVar(&o.Check, "check", "", "Trusted local shell command for engineering, QA and release")
	flags.StringVar(&o.QualityCheck, "quality-check", "", "Trusted playtest writing report.json (playtest string, frames array of 2-4 PNG filenames) in $KAJI_REVIEW_DIR for three independent reviews")
	flags.StringVar(&o.DesignCheck, "design-check", "", "Trusted local shell command to verify design files before engineering")
	flags.BoolVar(&o.Unlimited, "unlimited", false, "Allow subscription turns without a cumulative turn ceiling for this delivery")
	flags.IntVar(&o.MaxTurns, "max-turns", 0, "Cumulative turn ceiling including failures (1–40 new turns per invocation)")
	flags.BoolVar(&o.ApproveLocal, "approve-local", false, "Approve a checked local ZIP and close the final strategy review without funding further work")
	flags.BoolVar(&o.Resume, "resume", false, "Resume the original project, counting all previous attempts against --max-turns")
	flags.BoolVar(&o.Preflight, "preflight", false, "Verify login, output, isolated daemon and Git setup without dispatching work or running the check")
	flags.BoolVar(&interactive, "review", false, "Pause on a manager escalation for an explicit stage decision on stdin")
	deliver.MarkFlagsMutuallyExclusive("review", "preflight")
	deliver.MarkFlagsMutuallyExclusive("resume", "preflight")
	deliver.MarkFlagsMutuallyExclusive("approve-local", "preflight")
	deliver.MarkFlagsOneRequired("approve-local", "preflight")
	deliver.MarkFlagsMutuallyExclusive("max-turns", "unlimited")
	deliver.MarkFlagsOneRequired("max-turns", "unlimited")
	for _, flag := range []string{"output", "check"} {
		_ = deliver.MarkFlagRequired(flag)
	}
	var path string
	status := &cobra.Command{Use: "status", Args: cobra.NoArgs, Short: "Read saved delivery progress offline without starting a daemon or using model turns", RunE: func(cmd *cobra.Command, args []string) error {
		dir, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		result, err := server.ReadDeliveryProgress(dir)
		if err != nil {
			return err
		}
		cmdutil.PrintOutput(result, func() {
			closed := 0
			for _, stage := range result.Stages {
				if test := stage.ReleaseTest; test != nil {
					fmt.Fprintf(cmd.OutOrStdout(), "ZIP playtest %s %q\n", test.SHA256, test.Playtest)
				}
				for i, q := range stage.QualityRounds {
					fmt.Fprintf(cmd.OutOrStdout(), "Playtest %d %.10s %q\n", i+1, q.Tree, q.Playtest)
					for _, v := range q.Verdicts {
						fmt.Fprintf(cmd.OutOrStdout(), "%s %d/10 %s %q %q\n", v.Role, v.Score, v.Action, v.Observation, v.Fix)
					}
					if q.Failure != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "Review failed: %q\n", q.Failure)
					}
				}
				if stage.Closed {
					closed++
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s  %d/%d stages closed  %s\n", result.State, closed, len(result.Stages), deliveryTurns(result))
			if result.Package.Path != "" {
				fmt.Fprintln(cmd.OutOrStdout(), result.Package.Path)
			}
			if result.StopReason != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "%q\n", result.StopReason)
			}
		})
		return nil
	}}
	status.Flags().StringVar(&path, "output", "", "Delivery directory")
	_ = status.MarkFlagRequired("output")
	root.AddCommand(deliver, status, newStudioOrderCmd(), newStudioAssignCmd(), newStudioListCmd(), newStudioShowCmd(), newStudioWatchCmd(), newStudioAcceptCmd(), newStudioReviseCmd(), newStudioControlCmd(), newStudioPackageCmd(),
		newStudioOperationsCmd(), newStudioLimitsCmd(), newStudioReportsCmd(), newStudioStaffCmd(), newStudioProfileCmd())
	return root
}

func deliveryTurns(result server.DeliveryResult) string {
	if result.Unlimited {
		return fmt.Sprintf("%d turns (unlimited)", result.Turns)
	}
	return fmt.Sprintf("%d/%d turns", result.Turns, result.Limit)
}

func deliveryReviewer(in io.Reader, out io.Writer) func(context.Context, protocol.BotItem) error {
	reader := bufio.NewReader(in)
	return func(ctx context.Context, it protocol.BotItem) error {
		m := it.Studio
		accept := fmt.Sprintf("accept %d", m.Stage+1)
		fmt.Fprintf(out, "Stage %d %s\nReport: %q\nEscalation: %q\nType %q to accept this local stage only. Any other response stops delivery.\n", m.Stage+1, m.Room, it.Summary, m.DecisionReason, accept)
		answer := make(chan bool, 1)
		go func() {
			line, err := reader.ReadString('\n')
			answer <- err == nil && strings.TrimSpace(line) == accept
		}()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ok := <-answer:
			if !ok {
				return errors.New("local stage was not accepted")
			}
			return ctx.Err()
		}
	}
}
