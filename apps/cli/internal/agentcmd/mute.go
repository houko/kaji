//go:build !js

package agentcmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newAgentMuteCmd mutes one agent's notifications, as newWorkspaceMuteCmd does a workspace's.
func newAgentMuteCmd() *cobra.Command {
	var forDur string
	var off bool
	cmd := &cobra.Command{
		Use:   "mute <agent-id>",
		Short: "Mute an agent's notifications until unmuted, for a while (--for 1h), or unmute it (--off)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			muted, until, err := cmdutil.MuteFlags(forDur, off, time.Now())
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveAgent(ctx, cl, args[0])
				if err != nil {
					return err
				}
				a, err = cl.SetAgentMute(ctx, protocol.AgentMuteRequest{AgentID: a.ID, Muted: muted, Until: until})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(a, func() { fmt.Printf("%-12s %s\n", a.ID, cmdutil.DescribeMute(a.Muted, a.MutedUntil)) })
				return nil
			})
		},
	}
	cmdutil.MuteFlagSet(cmd, &forDur, &off)
	return cmd
}
