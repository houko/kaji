//go:build !js

package agentcmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type markResult struct {
	AgentID string `json:"agentId"`
	Status  string `json:"status"`
}

func newAgentMarkReadCmd() *cobra.Command {
	var workspace string
	cmd := &cobra.Command{
		Use:   "mark-read [agent-id]...",
		Short: "Clear the unread finish or error of agents, or of a whole workspace; permissions and questions stay",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 0) == (workspace == "") {
				return errors.New("pass either agent IDs or --workspace")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				var results []markResult
				if workspace != "" {
					ws, err := cmdutil.FindWorkspace(ctx, cl, workspace)
					if err != nil {
						return err
					}
					cleared, err := cl.ClearWorkspaceAttention(ctx, ws.ID)
					if err != nil {
						return err
					}
					for _, id := range cleared {
						results = append(results, markResult{id, "read"})
					}
				} else {
					ids := make([]string, len(args))
					for i, ref := range args {
						a, err := cmdutil.ResolveAgent(ctx, cl, ref)
						if err != nil {
							return err
						}
						ids[i] = a.ID
					}
					agents, err := cl.ClearAgentAttention(ctx, ids...)
					if err != nil {
						return err
					}
					for _, a := range agents {
						status := "read"
						switch {
						case protocol.AgentNeedsInput(a):
							status = "needs input"
						case a.AttentionRequired:
							// The daemon leaves archived agents as they are.
							status = "archived, still unread"
						}
						results = append(results, markResult{a.ID, status})
					}
				}
				cmdutil.PrintOutput(results, func() {
					if len(results) == 0 {
						fmt.Println("Nothing was unread.")
						return
					}
					for _, r := range results {
						fmt.Printf("%s %s\n", r.AgentID, r.Status)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspace, "workspace", "", "Mark every agent of this workspace as read")
	return cmd
}

func newAgentMarkUnreadCmd() *cobra.Command {
	var workspace string
	cmd := &cobra.Command{
		Use:   "mark-unread --workspace <workspace-id>",
		Short: "Mark a workspace's latest finished agent as unread, to come back to it later",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cmdutil.FindWorkspace(ctx, cl, workspace)
				if err != nil {
					return err
				}
				id, err := cl.MarkWorkspaceUnread(ctx, ws.ID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(markResult{id, "unread"}, func() { fmt.Printf("%s unread\n", id) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspace, "workspace", "", "Workspace ID")
	_ = cmd.MarkFlagRequired("workspace")
	return cmd
}
