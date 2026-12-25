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

// newWorkspaceMuteCmd mutes a workspace's notifications while it stays listed (Amp thread mute), for a while or until unmuted, or unmutes it.
func newWorkspaceMuteCmd() *cobra.Command {
	var forDur string
	var off bool
	cmd := &cobra.Command{
		Use:   "mute <workspace-id>",
		Short: "Mute a workspace's notifications until unmuted, for a while (--for 1h), or unmute it (--off)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			muted, until, err := cmdutil.MuteFlags(forDur, off, time.Now())
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ws, err := cl.SetWorkspaceMute(ctx, protocol.WorkspaceMuteRequest{WorkspaceID: args[0], Muted: muted, Until: until})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(ws, func() { fmt.Printf("%-12s %s\n", ws.ID, cmdutil.DescribeMute(ws.Muted, ws.MutedUntil)) })
				return nil
			})
		},
	}
	cmdutil.MuteFlagSet(cmd, &forDur, &off)
	return cmd
}

// newWorkspaceLabelCmd adds and removes a workspace's labels by name, creating the labels a new name needs (Amp thread labels).
func newWorkspaceLabelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "Add or remove a workspace's labels by name, and manage the labels themselves"}
	edit := func(use, short string, adding bool) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <workspace-id> <name...>",
			Short: short,
			Args:  cobra.MinimumNArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				req := protocol.WorkspaceLabelsEditRequest{WorkspaceID: args[0]}
				if adding {
					req.Add = args[1:]
				} else {
					req.Remove = args[1:]
				}
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					res, err := cl.EditWorkspaceLabels(ctx, req)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(res, func() {
						for _, l := range res.Created {
							fmt.Printf("created label %s (%s)\n", l.Name, l.Color)
						}
						fmt.Printf("%-12s %s\n", res.Workspace.ID, strings.Join(res.Labels, ", "))
					})
					return nil
				})
			},
		}
	}
	cmd.AddCommand(
		edit("add", "Add labels; names are trimmed and lowercased, and a new name creates a label", true),
		edit("rm", "Remove labels", false),
		newLabelListCmd(),
		newLabelUpdateCmd(),
		newLabelDeleteCmd(),
	)
	return cmd
}
