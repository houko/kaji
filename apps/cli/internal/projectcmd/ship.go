//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newWorkspaceShipCmd ships a workspace (Amp's Ship): its session delivers the work under the project's delivery policy, after the target is confirmed unless --yes or the policy turns confirmation off.
func newWorkspaceShipCmd() *cobra.Command {
	var yes bool
	var sessionID string
	cmd := &cobra.Command{
		Use:   "ship <workspace-id>",
		Short: "Hand delivery to the workspace's session under the project's ship policy (trunk, branch and pull request, or a custom prompt)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.WorkspaceShipRequest{WorkspaceID: args[0], SessionID: sessionID}
			if !yes {
				var preview protocol.WorkspaceShipResponse
				if err := cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) (err error) {
					preview, err = shipPreview(ctx, cl, req)
					return err
				}); err != nil {
					return err
				}
				// The confirmation waits for a person, so the connection is opened again after it.
				if preview.Confirm {
					fmt.Fprintln(os.Stderr, describeShip(preview))
					if !cmdutil.Confirm("Ship?") {
						return errors.New("ship canceled")
					}
				}
			}
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ShipWorkspace(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					fmt.Println(describeShip(resp))
					if resp.Session != nil {
						fmt.Printf("Sent to %s (%s)\n", resp.Session.Title, resp.Session.ID)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Ship without asking for confirmation")
	cmdutil.SessionFlag(cmd, &sessionID, "Session to ship with (default: the workspace's running or most recent session, or a new one)")
	return cmd
}

func shipPreview(ctx context.Context, cl *client.Client, req protocol.WorkspaceShipRequest) (protocol.WorkspaceShipResponse, error) {
	req.DryRun = true
	return cl.ShipWorkspace(ctx, req)
}

func describeShip(resp protocol.WorkspaceShipResponse) string {
	session := "a new session"
	if resp.Session != nil {
		session = resp.Session.Title
	}
	return fmt.Sprintf("%s\nSession: %s", resp.Target.Describe(), session)
}

// newWorkspaceRestackCmd asks the workspace's session to rewrite its branch's commits into a clean series (Amp's Restack); the daemon saves the old head and checks the final tree when the session's turn ends.
func newWorkspaceRestackCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:   "restack <workspace-id>",
		Short: "Ask the workspace's session to rewrite its branch's commits into logical commits with an identical final tree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: args[0], SessionID: sessionID})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					r := resp.Restack
					fmt.Printf("Restacking %s: %d commits since %s, sent to %s (%s)\n", r.Branch, r.OldCommits, cmdutil.ShortRev(r.MergeBase), resp.Session.Title, resp.Session.ID)
					fmt.Printf("Old head %s saved as %s\n", cmdutil.ShortRev(r.OldHead), r.BackupRef)
					fmt.Printf("See the result with: kaji workspace restacks %s\n", r.WorkspaceID+cmdutil.OnArg())
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(cmd, &sessionID, "Session to restack with (default: the workspace's running or most recent session, or a new one)")
	return cmd
}
