//go:build !js

package projectcmd

import (
	"context"
	"encoding/json"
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

// mirrorApplyTimeout covers packing, downloading and applying a workspace once.
const mirrorApplyTimeout = 35 * time.Minute

// NewMirrorCmd builds `kaji mirror`: follow a session's workspace on a connected host in a clean local checkout (Amp `amp sync`), live until Ctrl-C or once with --apply.
func NewMirrorCmd() *cobra.Command {
	var host string
	var apply, detach bool
	cmd := &cobra.Command{
		Use:   "mirror <session-or-workspace> <local-dir>",
		Short: "Mirror a session's workspace on a connected host into a clean local checkout, live or once",
		Long:  "Checks out the session's commit on a kaji-mirror/<branch> branch of the local checkout and copies its uncommitted and untracked (not ignored) files. Live mirrors follow every change until Ctrl-C or `kaji mirror stop`, and pause when the checkout is edited locally; --apply copies once.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cmdutil.WorkingDir(args[1])
			if err != nil {
				return err
			}
			// A live mirror runs until interrupted.
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			if apply || detach {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, mirrorApplyTimeout)
				defer cancel()
			}
			events := make(chan protocol.MirrorSnapshot, 64)
			lost, onDisconnect := cmdutil.ConnectionLost()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{OnDisconnect: onDisconnect, OnEvent: func(sm protocol.SessionMessage) {
				if sm.Type != protocol.MsgMirrorChanged {
					return
				}
				var snap protocol.MirrorSnapshot
				if json.Unmarshal(sm.Data, &snap) == nil {
					select {
					case events <- snap:
					default:
					}
				}
			}})
			if err != nil {
				return err
			}
			defer cl.Close()
			req := protocol.MirrorStartRequest{SourceHostID: host, TargetDir: dir, Mode: protocol.MirrorModeLive}
			// Session and workspace IDs carry their kind in the prefix.
			if strings.HasPrefix(args[0], "se-") {
				req.SessionID = args[0]
			} else {
				req.WorkspaceID = args[0]
			}
			if apply {
				req.Mode = protocol.MirrorModeOnce
			}
			snap, err := cl.StartMirror(ctx, req)
			if err != nil {
				return err
			}
			if detach {
				printMirror(snap)
				return nil
			}
			if !cmdutil.StructuredOutput() {
				fmt.Fprintf(os.Stderr, "Mirroring %s on %s into %s (%s)\n", mirrorWorkspaceName(snap), snap.SourceHostName, snap.TargetDir, snap.MirrorBranch)
			}
			for {
				select {
				case ev := <-events:
					if ev.ID != snap.ID {
						continue
					}
					snap = ev
					if !cmdutil.StructuredOutput() {
						fmt.Fprintln(os.Stderr, mirrorStatusLine(snap))
					}
					switch {
					case snap.State == protocol.MirrorStopped:
						return errors.New("the mirror was stopped")
					case apply && snap.State == protocol.MirrorApplied:
						printMirror(snap)
						return nil
					case apply && snap.State == protocol.MirrorPaused:
						return fmt.Errorf("the mirror could not apply: %s", mirrorPauseText(snap))
					}
				case err := <-lost:
					return err
				case <-ctx.Done():
					if apply {
						return ctx.Err()
					}
					// Ctrl-C ends a live mirror; the checkout stays on the mirror branch.
					sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer scancel()
					if err := cl.StopMirror(sctx, snap.ID, false); err != nil {
						return err
					}
					if !cmdutil.StructuredOutput() {
						fmt.Fprintf(os.Stderr, "Stopped; %s stays on %s\n", snap.TargetDir, snap.MirrorBranch)
					}
					return nil
				}
			}
		},
	}
	cmd.Flags().StringVar(&host, "from", "", "Connected host the workspace is on (id, serverId or name); optional with one online host")
	cmd.Flags().BoolVar(&apply, "apply", false, "Copy the workspace once instead of following it")
	cmd.Flags().BoolVar(&detach, "detach", false, "Leave the mirror running in the daemon and return at once")
	cmd.AddCommand(newMirrorListCmd(), newMirrorStopCmd(), newMirrorPauseCmd(true), newMirrorPauseCmd(false))
	return cmd
}

func newMirrorListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List workspace mirrors",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListMirrors(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				if cmdutil.FlagQuiet {
					for _, m := range list {
						fmt.Println(m.ID)
					}
					return
				}
				rows := make([][]string, 0, len(list))
				for _, m := range list {
					rows = append(rows, []string{m.ID, mirrorWorkspaceName(m), m.SourceHostName, m.TargetDir, m.Mode, mirrorStateText(m)})
				}
				cmdutil.PrintTable([]string{"ID", "WORKSPACE", "HOST", "CHECKOUT", "MODE", "STATE"}, rows)
			})
			return nil
		},
	}
}

func newMirrorStopCmd() *cobra.Command {
	var restore bool
	cmd := &cobra.Command{
		Use:   "stop <mirror-id>",
		Short: "Stop a workspace mirror",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if err := cl.StopMirror(ctx, args[0], restore); err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"mirrorId": args[0], "stopped": true, "restored": restore}, func() {
				if restore {
					fmt.Printf("Stopped %s and switched the checkout back\n", args[0])
					return
				}
				fmt.Printf("Stopped %s\n", args[0])
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&restore, "restore", false, "Discard the mirrored changes and switch the checkout back to its original branch")
	return cmd
}

func printMirror(m protocol.MirrorSnapshot) {
	cmdutil.PrintOutput(m, func() {
		fmt.Printf("%s: %s on %s -> %s (%s, %s)\n", m.ID, mirrorWorkspaceName(m), m.SourceHostName, m.TargetDir, m.MirrorBranch, mirrorStateText(m))
		for _, s := range m.Skipped {
			fmt.Printf("  skipped %s: %s\n", s.Path, s.Reason)
		}
	})
}

func mirrorWorkspaceName(m protocol.MirrorSnapshot) string {
	if m.WorkspaceTitle != "" {
		return m.WorkspaceTitle
	}
	return m.WorkspaceID
}

func mirrorStateText(m protocol.MirrorSnapshot) string {
	if m.State == protocol.MirrorPaused {
		return "paused: " + mirrorPauseText(m)
	}
	return m.State
}

func mirrorPauseText(m protocol.MirrorSnapshot) string {
	text := strings.ReplaceAll(m.PauseReason, "_", " ")
	if m.Error != "" {
		text += " (" + m.Error + ")"
	}
	return text
}

func mirrorStatusLine(m protocol.MirrorSnapshot) string {
	line := time.Now().Format("15:04:05") + " " + mirrorStateText(m)
	if m.HeadSHA != "" && m.State != protocol.MirrorPaused {
		line += " at " + m.HeadSHA[:min(len(m.HeadSHA), 8)]
	}
	return line
}
