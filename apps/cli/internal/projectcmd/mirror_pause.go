//go:build !js

package projectcmd

import (
	"context"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func newMirrorPauseCmd(pause bool) *cobra.Command {
	use, short := "pause <mirror-id>", "Pause a live mirror, leaving its checkout as it is"
	if !pause {
		use, short = "resume <mirror-id>", "Resume a paused mirror; a checkout with local changes must be cleaned first"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.PauseMirror(ctx, args[0], pause)
				if err != nil {
					return err
				}
				printMirror(snap)
				return nil
			})
		},
	}
}
