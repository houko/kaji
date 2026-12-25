//go:build !js

package projectcmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// addWorkspaceLifecycleCommands adds worktree setup, archive and recovery subcommands (Paseo `workspace setup`, `workspace archive`, recovery restore).
func addWorkspaceLifecycleCommands(cmd *cobra.Command) {
	cmd.AddCommand(&cobra.Command{
		Use:   "setup <workspace-id>",
		Short: "Allow and run worktree setup for a workspace (re-runs it when already allowed)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.RunWorkspaceSetup(ctx, args[0])
				if err != nil {
					return err
				}
				status := "already_running"
				if resp.Started {
					status = "started"
				}
				cmdutil.PrintOutput(map[string]any{"workspaceId": resp.WorkspaceID, "status": status, "allowed": resp.Allowed}, func() {
					fmt.Printf("%-12s %s\n", resp.WorkspaceID, status)
				})
				return nil
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "setup-status <workspace-id>",
		Short: "Show the latest worktree setup status and per-command results",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.WorkspaceSetupStatus(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					snap := resp.Snapshot
					if snap == nil {
						fmt.Println("no setup has run for this workspace since the daemon started")
						return
					}
					fmt.Printf("status: %s\n", snap.Status)
					if snap.Error != "" {
						fmt.Printf("error: %s\n", snap.Error)
					}
					for _, c := range snap.Detail.Commands {
						code := "-"
						if c.ExitCode != nil {
							code = fmt.Sprint(*c.ExitCode)
						}
						fmt.Printf("%d. %-10s exit=%-3s %6dms  %s\n", c.Index, c.Status, code, c.DurationMs, c.Command)
						if log := strings.TrimRight(c.Log, "\r\n"); c.Status == protocol.SetupCommandFailed && log != "" {
							for line := range strings.Lines(log + "\n") {
								fmt.Print("   | " + line)
							}
						}
					}
					for _, dir := range snap.Detail.SharedDirectories {
						if dir.Linked {
							fmt.Printf("shared: %s\n", dir.Path)
						} else {
							fmt.Printf("shared: %s skipped (%s)\n", dir.Path, dir.Reason)
						}
					}
					for _, pending := range snap.PendingCommands {
						fmt.Printf("pending: %s\n", pending)
					}
				})
				return nil
			})
		},
	})
	archive := &cobra.Command{
		Use:   "archive <workspace-id>",
		Short: "Archive a workspace, stopping its sessions, terminals and scripts",
		Args:  cobra.ExactArgs(1),
	}
	removeWorktree := archive.Flags().Bool("remove-worktree", false, "run worktree teardown and remove the worktree directory; refused while it has uncommitted changes or local files at risk")
	force := archive.Flags().Bool("force", false, "remove the worktree even with uncommitted changes or local files at risk")
	dryRun := archive.Flags().Bool("dry-run", false, "only say whether the worktree has uncommitted changes and list the git-ignored files no other checkout has, which --remove-worktree would lose")
	archive.RunE = func(cmd *cobra.Command, args []string) error {
		timeout := time.Minute
		if *removeWorktree {
			// The teardown commands have a deadline of their own.
			timeout = 15 * time.Minute
		}
		return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
			if *dryRun {
				return printArchiveRisk(ctx, cl, args[0])
			}
			archive := func() (protocol.Workspace, error) { return cl.ArchiveWorkspace(ctx, args[0], false, *force) }
			if *removeWorktree {
				archive = func() (protocol.Workspace, error) { return cl.ArchiveWorkspaceWithWorktree(ctx, args[0], *force) }
			}
			ws, err := archive()
			if err != nil {
				return err
			}
			note := ""
			if *removeWorktree {
				list, err := cl.ListWorkspaces(ctx, false)
				if err != nil {
					return err
				}
				if ws.Kind != protocol.WorkspaceKindWorktree {
					note = fmt.Sprintf("The folder %s stays, because Kaji did not create it for this workspace. If it is a worktree, kaji worktree archive removes it.", ws.Cwd)
				}
				for _, w := range list {
					if w.ID == ws.ID {
						return fmt.Errorf("workspace %s was restored while its worktree was being removed, so it is not archived", ws.ID)
					}
					if w.Cwd == ws.Cwd && ws.Kind == protocol.WorkspaceKindWorktree {
						note = fmt.Sprintf("The worktree %s stays, because workspace %s uses it too.", ws.Cwd, w.ID)
					}
				}
			}
			cmdutil.PrintOutput(ws, func() { fmt.Printf("%-12s archived\n", ws.ID) })
			if note != "" {
				fmt.Fprintln(os.Stderr, note)
			}
			return nil
		})
	}
	cmd.AddCommand(archive)
	cmd.AddCommand(&cobra.Command{
		Use:   "recovery <workspace-id>",
		Short: "Inspect whether an archived or missing workspace can be restored",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withLifecycleClient(func(ctx context.Context, cl *client.Client) error {
				st, err := cl.InspectWorkspaceRecovery(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() {
					if st.Kind == protocol.RecoveryKindRecoverable {
						fmt.Printf("%-12s recoverable (%s)\n", st.WorkspaceID, st.Action)
					} else {
						fmt.Printf("%-12s unavailable: %s\n", st.WorkspaceID, st.Message)
					}
					if st.WorktreeRemovalError != nil {
						fmt.Println(worktreeRemovalNote(st.WorkspaceID, *st.WorktreeRemovalError))
					}
				})
				return nil
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "restore <workspace-id>",
		Short: "Unarchive a workspace, recreating its worktree on its branch when the directory is gone or a removal left only part of it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.RestoreWorkspace(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() { fmt.Printf("%-12s %s\n", resp.WorkspaceID, resp.Action) })
				return nil
			})
		},
	})
	addWorkspaceCleanupCommands(cmd)
}

func withLifecycleClient(fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}
