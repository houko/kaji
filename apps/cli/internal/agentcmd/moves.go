//go:build !js

package agentcmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// newAgentMovesCmd follows up on what `kaji agent move` and `kaji agent copy` started and on moves agents ask for.
func newAgentMovesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "moves", Short: "List and cancel moves between hosts, and decline a move an agent asked for"}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "ls",
			Short: "List running and recent moves, newest first",
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					list, err := cl.ListAgentMoves(ctx)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(list, func() {
						if len(list) == 0 {
							fmt.Println("No moves.")
							return
						}
						rows := make([][]string, len(list))
						for i, m := range list {
							detail := m.Error
							switch {
							case m.Result != nil:
								detail = "as " + m.Result.AgentID
							case !m.Finished() && m.TotalBytes > 0:
								detail = moveBytes(m.SentBytes) + " / " + moveBytes(m.TotalBytes)
							}
							rows[i] = []string{m.ID, m.Mode, m.Phase, m.AgentID, cmdutil.FirstNonEmpty(m.HostName, m.HostID), m.StartedAt.Local().Format("2006-01-02 15:04"), cmdutil.OrDash(cmdutil.OneLine(detail, 120))}
						}
						cmdutil.PrintTable([]string{"MOVE ID", "MODE", "PHASE", "AGENT", "HOST", "STARTED", "DETAIL"}, rows)
					})
					return nil
				})
			},
		},
		&cobra.Command{
			Use:   "cancel <move-id>",
			Short: "Cancel a running move before the destination imports the agent",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					if err := cl.CancelAgentMove(ctx, args[0]); err != nil {
						return err
					}
					cmdutil.PrintDone("canceled", args[0], "Canceled "+args[0])
					return nil
				})
			},
		},
		&cobra.Command{
			Use:   "dismiss <agent-id>",
			Short: "Decline the move an agent asked for",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					a, err := cmdutil.ResolveAgent(ctx, cl, args[0])
					if err != nil {
						return err
					}
					p := a.MoveProposal
					if p == nil {
						return fmt.Errorf("%s has not asked to move", a.ID)
					}
					if err := cl.DismissAgentMoveProposal(ctx, a.ID); err != nil {
						return err
					}
					cmdutil.PrintDone("dismissed", a.ID, fmt.Sprintf("Declined the %s of %s to %s", p.Mode, a.ID, cmdutil.FirstNonEmpty(p.HostName, p.HostID)))
					return nil
				})
			},
		},
	)
	return cmd
}
