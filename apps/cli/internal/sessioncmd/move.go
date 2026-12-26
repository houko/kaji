//go:build !js

package sessioncmd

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

// sessionMoveCLITimeout covers the estimate, the transfer and the destination's import.
const sessionMoveCLITimeout = 35 * time.Minute

// newSessionMoveCmd builds `kaji session move` and `kaji session copy`: continue an idle session with its uncommitted code on another connected host (T3 Code "Continue on another machine", Cindy "Copy to another computer").
func newSessionMoveCmd(mode string) *cobra.Command {
	var host string
	var addProject, detach bool
	short := "Continue an idle session on another connected host; this one becomes read-only"
	if mode == protocol.SessionMoveModeCopy {
		short = "Copy an idle session and its uncommitted code to another connected host"
	}
	cmd := &cobra.Command{
		Use:   mode + " <session-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), sessionMoveCLITimeout)
			defer cancel()
			events := make(chan protocol.SessionMoveSnapshot, 64)
			lost, onDisconnect := cmdutil.ConnectionLost()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{OnDisconnect: onDisconnect, OnEvent: func(sm protocol.SessionMessage) {
				if sm.Type != protocol.MsgSessionMoveProgress {
					return
				}
				var snap protocol.SessionMoveSnapshot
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
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			req := protocol.SessionMoveRequest{SessionID: a.ID, HostID: host, Mode: mode, AddProject: addProject}
			est, err := cl.EstimateSessionMove(ctx, req)
			if err != nil {
				return err
			}
			if est.Blocked(addProject) {
				return sessionMoveBlockedError(est)
			}
			if !cmdutil.StructuredOutput() {
				fmt.Fprintf(os.Stderr, "Sending %s to %s: %d files, %s, %d unpushed commits\n", a.ID, est.HostName, est.Files, moveBytes(est.Bytes), est.Commits)
			}
			snap, err := cl.StartSessionMove(ctx, req)
			if err != nil {
				return err
			}
			for !detach && !snap.Finished() {
				select {
				case ev := <-events:
					if ev.ID != snap.ID {
						continue
					}
					snap = ev
					if !cmdutil.StructuredOutput() && ev.Phase == protocol.SessionMoveSending && ev.TotalBytes > 0 {
						fmt.Fprintf(os.Stderr, "\r%s / %s · avg %s/s ", moveBytes(ev.SentBytes), moveBytes(ev.TotalBytes), moveBytes(ev.BytesPerSec))
					}
				case err := <-lost:
					return fmt.Errorf("lost the daemon while %s was on its way to %s, see kaji session moves%s: %w", a.ID, snap.HostName, cmdutil.OnArg(), err)
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if !cmdutil.StructuredOutput() && !detach {
				fmt.Fprintln(os.Stderr)
			}
			if snap.Phase == protocol.SessionMoveFailed {
				return errors.New(snap.Error)
			}
			if snap.Phase == protocol.SessionMoveCanceled {
				return fmt.Errorf("the %s of %s to %s was canceled", mode, a.ID, snap.HostName)
			}
			out := map[string]any{"moveId": snap.ID, "sessionId": a.ID, "host": snap.HostName, "mode": mode, "status": snap.Phase}
			if r := snap.Result; r != nil {
				out["targetSessionId"], out["workspaceId"], out["branch"], out["cwd"] = r.SessionID, r.WorkspaceID, r.Branch, r.Cwd
				if len(r.Skipped) > 0 {
					out["skipped"] = r.Skipped
				}
			}
			cmdutil.PrintOutput(out, func() {
				r := snap.Result
				if r == nil {
					fmt.Printf("%s %s to %s: %s\n", strings.ToUpper(mode[:1])+mode[1:], a.ID, snap.HostName, snap.Phase)
					return
				}
				fmt.Printf("Continued %s on %s as %s (branch %s)\n", a.ID, snap.HostName, r.SessionID, r.Branch)
				for _, s := range r.Skipped {
					fmt.Printf("  skipped %s: %s\n", s.Path, s.Reason)
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "to", "", "Destination (id, serverId or name), a connected host of the computer the session runs on")
	cmd.Flags().BoolVar(&addProject, "add-project", false, "Clone the repository on the destination when no project there has it")
	cmd.Flags().BoolVar(&detach, "detach", false, "Return once the transfer starts instead of waiting for it")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func sessionMoveBlockedError(est protocol.SessionMoveEstimate) error {
	var reasons []string
	for _, b := range est.Blockers {
		r := strings.ReplaceAll(b.Code, "_", " ")
		if b.Detail != "" {
			r += " (" + b.Detail + ")"
		}
		if b.Code == protocol.SessionMoveBlockProjectMissing {
			r += "; pass --add-project to clone it there"
		}
		if b.Code == protocol.SessionMoveBlockTooLarge {
			r += "; push the branch first"
		}
		reasons = append(reasons, r)
	}
	return fmt.Errorf("the session cannot move: %s", strings.Join(reasons, "; "))
}

func moveBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
