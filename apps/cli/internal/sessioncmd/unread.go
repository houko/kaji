//go:build !js

package sessioncmd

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
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
}

func newSessionMarkReadCmd() *cobra.Command {
	var workspace string
	cmd := &cobra.Command{
		Use:   "mark-read [session-id]...",
		Short: "Clear the unread finish or error of sessions, or of a whole workspace; permissions and questions stay",
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 0) == (workspace == "") {
				return errors.New("pass either session IDs or --workspace")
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
						a, err := cmdutil.ResolveSession(ctx, cl, ref)
						if err != nil {
							return err
						}
						ids[i] = a.ID
					}
					sessions, err := cl.ClearSessionAttention(ctx, ids...)
					if err != nil {
						return err
					}
					for _, a := range sessions {
						status := "read"
						switch {
						case protocol.SessionNeedsInput(a):
							status = "needs input"
						case a.AttentionRequired:
							// The daemon leaves archived sessions as they are.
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
						fmt.Printf("%s %s\n", r.SessionID, r.Status)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspace, "workspace", "", "Mark every session of this workspace as read")
	return cmd
}

func newSessionMarkUnreadCmd() *cobra.Command {
	var workspace string
	cmd := &cobra.Command{
		Use:   "mark-unread --workspace <workspace-id>",
		Short: "Mark a workspace's latest finished session as unread, to come back to it later",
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
