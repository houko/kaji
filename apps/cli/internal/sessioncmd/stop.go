//go:build !js

package sessioncmd

import (
	"context"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func NewStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <session-id>",
		Short: "Abort a session's running turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			if err := cl.AbortSession(ctx, ag.ID); err != nil {
				return err
			}
			cmdutil.PrintDone("stopped", ag.ID, "Stopped "+ag.ID)
			return nil
		},
	}
}
