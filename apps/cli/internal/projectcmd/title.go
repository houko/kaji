//go:build !js

package projectcmd

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// newWorkspaceTitleCmd groups the workspace title commands: regenerate the title with the metadata model.
func newWorkspaceTitleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "title", Short: "Generate workspace titles with the metadata generation model"}
	var force bool
	regen := &cobra.Command{
		Use:   "regenerate <workspace-id>",
		Short: "Replace a workspace's title with one generated from its first prompt (the branch keeps its name)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.MetadataRequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.RegenerateWorkspaceTitle(ctx, args[0], force)
				if err != nil {
					return err
				}
				cmdutil.PrintTitle(saved.ID, saved.Title, saved.TitleSource)
				return nil
			})
		},
	}
	regen.Flags().BoolVar(&force, "force", false, "Also replace a title the user chose")
	cmd.AddCommand(regen)
	return cmd
}
