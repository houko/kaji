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

// newWorkspaceShipCmd ships a workspace (Amp's Ship): its agent delivers the work under the project's delivery policy, after the target is confirmed unless --yes or the policy turns confirmation off.
func newWorkspaceShipCmd() *cobra.Command {
	var yes bool
	var agentID string
	cmd := &cobra.Command{
		Use:   "ship <workspace-id>",
		Short: "Hand delivery to the workspace's agent under the project's ship policy (trunk, branch and pull request, or a custom prompt)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.WorkspaceShipRequest{WorkspaceID: args[0], AgentID: agentID}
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
					if resp.Agent != nil {
						fmt.Printf("Sent to %s (%s)\n", resp.Agent.Title, resp.Agent.ID)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Ship without asking for confirmation")
	cmd.Flags().StringVar(&agentID, "agent", "", "Agent to ship with (default: the workspace's running or most recent agent, or a new one)")
	return cmd
}

func shipPreview(ctx context.Context, cl *client.Client, req protocol.WorkspaceShipRequest) (protocol.WorkspaceShipResponse, error) {
	req.DryRun = true
	return cl.ShipWorkspace(ctx, req)
}

func describeShip(resp protocol.WorkspaceShipResponse) string {
	agent := "a new agent"
	if resp.Agent != nil {
		agent = resp.Agent.Title
	}
	return fmt.Sprintf("%s\nAgent: %s", resp.Target.Describe(), agent)
}

// newWorkspaceRestackCmd asks the workspace's agent to rewrite its branch's commits into a clean series (Amp's Restack); the daemon saves the old head and checks the final tree when the agent's turn ends.
func newWorkspaceRestackCmd() *cobra.Command {
	var agentID string
	cmd := &cobra.Command{
		Use:   "restack <workspace-id>",
		Short: "Ask the workspace's agent to rewrite its branch's commits into logical commits with an identical final tree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: args[0], AgentID: agentID})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp, func() {
					r := resp.Restack
					fmt.Printf("Restacking %s: %d commits since %s, sent to %s (%s)\n", r.Branch, r.OldCommits, cmdutil.ShortRev(r.MergeBase), resp.Agent.Title, resp.Agent.ID)
					fmt.Printf("Old head %s saved as %s\n", cmdutil.ShortRev(r.OldHead), r.BackupRef)
					fmt.Printf("See the result with: kaji workspace restacks %s\n", r.WorkspaceID+cmdutil.OnArg())
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&agentID, "agent", "", "Agent to restack with (default: the workspace's running or most recent agent, or a new one)")
	return cmd
}
