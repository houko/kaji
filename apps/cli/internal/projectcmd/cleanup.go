//go:build !js

package projectcmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workspaceCleanupTimeout bounds a cleanup run or disk usage scan, which tear down and walk many worktrees.
const workspaceCleanupTimeout = 30 * time.Minute

// addWorkspaceCleanupCommands adds `workspace cleanup preview|run|report` and `workspace space` (Orca `workspace cleanup` and space analysis).
func addWorkspaceCleanupCommands(cmd *cobra.Command) {
	cleanup := &cobra.Command{
		Use:   "cleanup",
		Short: "Preview, run and review rule-based workspace cleanup",
	}
	var previewProject string
	preview := &cobra.Command{
		Use:   "preview",
		Short: "Show what a cleanup run would do now and why the rest stay",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.PreviewWorkspaceCleanup(ctx, previewProject)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					rows := make([][]string, 0, len(resp.Candidates))
					for _, c := range resp.Candidates {
						size := "-"
						if c.SizeKnown {
							size = protocol.FormatBytes(uint64(c.SizeBytes))
						}
						rows = append(rows, []string{string(c.Action), c.WorkspaceID, cmdutil.OrDash(c.Title), cmdutil.OrDash(c.Branch), cliAge(c.LastActivityAt), size, cleanupGitSummary(c.Git), cleanupWhy(c.Reason, c.Keep, c.DaysLeft)})
					}
					cmdutil.PrintTable([]string{"ACTION", "WORKSPACE", "TITLE", "BRANCH", "ACTIVE", "SIZE", "GIT", "WHY"}, rows)
				})
				return nil
			})
		},
	}
	preview.Flags().StringVar(&previewProject, "project", "", "limit the preview to one project id")
	cleanup.AddCommand(preview)

	run := &cobra.Command{
		Use:   "run [workspace-id...]",
		Short: "Run the cleanup rules now, or clean up the listed workspaces",
	}
	force := run.Flags().Bool("force", false, "delete listed workspaces despite uncommitted, unpushed or local-only work")
	run.RunE = func(cmd *cobra.Command, args []string) error {
		if *force && len(args) == 0 {
			return fmt.Errorf("--force needs the workspaces to clean up; rule runs never force")
		}
		return withCleanupClient(func(ctx context.Context, cl *client.Client) error {
			res, err := cl.RunWorkspaceCleanup(ctx, protocol.WorkspaceCleanupRunRequest{WorkspaceIDs: args, Force: *force})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() { printCleanupRun(res) })
			return cleanupRunError(res, len(args) > 0)
		})
	}
	cleanup.AddCommand(run)

	cleanup.AddCommand(&cobra.Command{
		Use:   "report",
		Short: "Show the latest cleanup runs and when the next one is due",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				rep, err := cl.WorkspaceCleanupReport(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(rep, func() {
					switch {
					case rep.Running:
						fmt.Println("a cleanup run is in progress")
					case rep.NextRunAt != nil:
						fmt.Printf("next run: %s\n", rep.NextRunAt.Local().Format(time.DateTime))
					default:
						fmt.Println("no cleanup rule is on")
					}
					if len(rep.Runs) == 0 {
						fmt.Println("no cleanup has run yet")
						return
					}
					rows := make([][]string, 0, len(rep.Runs))
					for _, r := range rep.Runs {
						rows = append(rows, []string{r.ID, r.StartedAt.Local().Format(time.DateTime), r.Trigger, fmt.Sprint(r.Removed), fmt.Sprint(r.Archived), fmt.Sprint(r.Kept), fmt.Sprint(r.Failed), protocol.FormatBytes(uint64(r.FreedBytes))})
					}
					cmdutil.PrintTable([]string{"RUN", "STARTED", "TRIGGER", "REMOVED", "ARCHIVED", "KEPT", "FAILED", "FREED"}, rows)
				})
				return nil
			})
		},
	})
	cleanup.AddCommand(newCleanupKeptBranchesCmd(), newCleanupDeleteBranchesCmd())
	cmd.AddCommand(cleanup)

	var spaceProject string
	space := &cobra.Command{
		Use:   "space",
		Short: "Measure the disk usage of every worktree workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCleanupClient(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ScanWorkspaceSpace(ctx, protocol.WorkspaceSpaceScanRequest{ProjectID: spaceProject}, nil)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					rows := make([][]string, 0, len(res.Workspaces))
					for _, u := range res.Workspaces {
						size := protocol.FormatBytes(uint64(u.TotalBytes))
						if u.Partial {
							size = ">" + size
						}
						var top []string
						for _, e := range u.Entries {
							if len(top) == 3 {
								break
							}
							top = append(top, e.Name+" "+protocol.FormatBytes(uint64(e.Bytes)))
						}
						rows = append(rows, []string{u.WorkspaceID, cmdutil.OrDash(u.Title), size, protocol.FormatBytes(uint64(u.ReclaimableBytes)), cmdutil.OrDash(strings.Join(top, ", "))})
					}
					cmdutil.PrintTable([]string{"WORKSPACE", "TITLE", "SIZE", "RECLAIMABLE", "LARGEST"}, rows)
					fmt.Printf("total %s, reclaimable %s\n", protocol.FormatBytes(uint64(res.TotalBytes)), protocol.FormatBytes(uint64(res.ReclaimableBytes)))
				})
				return nil
			})
		},
	}
	space.Flags().StringVar(&spaceProject, "project", "", "limit the scan to one project id")
	cmd.AddCommand(space)
}

func withCleanupClient(fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), workspaceCleanupTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// cleanupRunError names the workspaces a run did not clean up: those that failed, and with named the ones it was asked for and kept. A run by the rules keeps workspaces as a matter of course.
func cleanupRunError(res protocol.WorkspaceCleanupRun, named bool) error {
	var left []string
	for _, r := range res.Rows {
		switch {
		case r.Outcome == protocol.CleanupFailed:
			left = append(left, r.WorkspaceID+": "+r.Error)
		case named && r.Outcome == protocol.CleanupKept:
			left = append(left, r.WorkspaceID+": "+cleanupWhy(r.Reason, r.Keep, 0))
		}
	}
	if len(left) == 0 {
		return nil
	}
	return fmt.Errorf("not cleaned up: %s", strings.Join(left, "; "))
}

func printCleanupRun(res protocol.WorkspaceCleanupRun) {
	fmt.Printf("removed %d, archived %d, kept %d, failed %d, freed %s\n", res.Removed, res.Archived, res.Kept, res.Failed, protocol.FormatBytes(uint64(res.FreedBytes)))
	rows := make([][]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		note := cleanupWhy(r.Reason, r.Keep, 0)
		if r.Error != "" {
			note = r.Error
		}
		if r.BranchKept != "" {
			note += "; kept branch " + r.BranchKept
		}
		rows = append(rows, []string{string(r.Outcome), r.WorkspaceID, cmdutil.OrDash(r.Title), note})
	}
	cmdutil.PrintTable([]string{"OUTCOME", "WORKSPACE", "TITLE", "NOTE"}, rows)
}

func cleanupGitSummary(g protocol.WorkspaceCleanupGit) string {
	var parts []string
	switch {
	case !g.Checked:
		parts = append(parts, "unknown")
	case g.Dirty:
		parts = append(parts, fmt.Sprintf("dirty +%d -%d", g.Additions, g.Deletions))
	default:
		parts = append(parts, "clean")
	}
	if g.Unpushed > 0 {
		parts = append(parts, fmt.Sprintf("%d unpushed", g.Unpushed))
	}
	if g.PRState != "" {
		parts = append(parts, fmt.Sprintf("PR #%d %s", g.PRNumber, g.PRState))
	}
	return strings.Join(parts, ", ")
}

func cleanupWhy(reason protocol.WorkspaceCleanupReason, keep protocol.WorkspaceCleanupKeepCause, daysLeft int) string {
	switch {
	case keep == protocol.KeepWaiting:
		return fmt.Sprintf("inactive rule in %d day(s)", daysLeft)
	case keep != "" && reason != "":
		return string(reason) + ", kept: " + strings.ReplaceAll(string(keep), "_", " ")
	case keep != "":
		return strings.ReplaceAll(string(keep), "_", " ")
	}
	return strings.ReplaceAll(string(reason), "_", " ")
}

// cliAge renders how long ago t was in whole minutes, hours or days.
func cliAge(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
}
