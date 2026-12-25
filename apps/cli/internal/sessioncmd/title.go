//go:build !js

package sessioncmd

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// newSessionTitleCmd groups the session title commands: regenerate the title with the metadata model.
func newSessionTitleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "title", Short: "Generate session titles with the metadata generation model"}
	var force bool
	regen := &cobra.Command{
		Use:   "regenerate <session-id>",
		Short: "Replace a session's title with one generated from its first prompt and reply",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.MetadataRequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				saved, err := cl.RegenerateSessionTitle(ctx, a.ID, force)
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
