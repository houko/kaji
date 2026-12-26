//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var gcKindNames = map[protocol.GCKind]string{
	protocol.GCDaemonBuild: "daemon build",
	protocol.GCDownload:    "download",
	protocol.GCWorktree:    "worktree",
	protocol.GCBuildCache:  "build cache",
	protocol.GCTemp:        "temporary files",
}

// NewGCCmd is kaji gc.
func NewGCCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Free disk space that Kaji uses and nothing needs any more",
		Long: "Remove daemon builds other than the current and the previous one, old downloads, the worktrees of merged pull requests and of workspaces archived a while ago, the least recently used part of build and test caches that grew too large, and temporary files that were left behind. " +
			"Worktrees with uncommitted or unpushed work, with files that only exist there or with a running session stay, and so do builds that a process still runs from.\n\n" +
			"The daemon also does this by itself every few hours and when the disk runs low. Its thresholds are the gc settings: kaji daemon config get gc.",
		Example: "  kaji gc --dry-run\n  kaji gc\n  kaji daemon config set gc.build_cache_max_gb 10",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return cmdutil.WithClient(workspaceCleanupTimeout, func(ctx context.Context, cl *client.Client) error {
				rep, err := cl.CollectGarbage(ctx, dryRun)
				if protocol.IsUnsupportedRPCError(err) {
					return fmt.Errorf("the daemon %s is too old for kaji gc; update it first", cl.ServerInfo().Version)
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(rep, func() { printGC(rep) })
				if len(rep.Errors) > 0 {
					return errors.New("not everything could be collected: " + strings.Join(rep.Errors, "; "))
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Only show what would be removed")
	return cmd
}

func printGC(rep protocol.GCReport) {
	size := func(n int64) string { return protocol.FormatBytes(uint64(n)) }
	var rows [][]string
	for _, kind := range protocol.GCKinds {
		for _, it := range rep.Items {
			if it.Kind != kind {
				continue
			}
			what := it.Path
			switch {
			case it.Title != "":
				what += " (" + it.Title + ")"
			case it.Kind == protocol.GCBuildCache:
				what += fmt.Sprintf(" (%d entries, of %s)", it.Files, size(it.TotalBytes))
				if it.ShortBytes > 0 {
					what += fmt.Sprintf("; %s over the limit stay, as they were used just now", size(it.ShortBytes))
				}
			}
			rows = append(rows, []string{gcKindNames[kind], size(it.Bytes), what})
		}
	}
	if len(rows) > 0 {
		cmdutil.PrintTable([]string{"KIND", "SIZE", "WHAT"}, rows)
		fmt.Println()
	}
	if len(rep.Kept) > 0 {
		rows = rows[:0]
		for _, k := range rep.Kept {
			why := cleanupWhy("", k.Keep, k.DaysLeft)
			if k.Keep == protocol.KeepWaiting {
				why = fmt.Sprintf("goes in %d day(s)", k.DaysLeft)
			}
			if k.PullRequest != "" {
				why = "merged, kept: " + k.Why()
			}
			rows = append(rows, []string{cmdutil.OrDash(k.Title), why, k.Path})
		}
		cmdutil.PrintTable([]string{"KEPT WORKTREE", "WHY", "PATH"}, rows)
		fmt.Println()
	}
	if rep.DryRun {
		fmt.Printf("Would free %s; %s is free now. Nothing was removed.\n", size(rep.FreedBytes), protocol.FormatBytes(rep.DiskFree))
		return
	}
	fmt.Printf("Freed %s; %s is free now, %s before.\n", size(rep.FreedBytes), protocol.FormatBytes(rep.DiskFree), protocol.FormatBytes(rep.DiskFreeBefore))
}
