//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewTailnetCmd controls the persistent host node, including on a headless computer.
func NewTailnetCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "tailscale", Short: "Manage this host's embedded Tailscale node"}
	for _, action := range []string{"status", "login", "logout"} {
		req := protocol.TailnetRequest{Action: action}
		sub := &cobra.Command{Use: action, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.Tailnet(ctx, req)
				for err == nil && action == "login" && st.AuthURL == "" && st.IP == "" && st.State != "NeedsMachineAuth" {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(300 * time.Millisecond):
					}
					st, err = cl.Tailnet(ctx, protocol.TailnetRequest{Action: "status"})
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() {
					fmt.Println(st.State)
					if st.IP != "" {
						fmt.Println(st.IP)
					}
					if st.AuthURL != "" {
						fmt.Println("Open this private sign-in link in your browser:", st.AuthURL)
					}
				})
				return nil
			})
		}}
		if action == "login" {
			sub.Flags().StringVar(&req.ControlURL, "control-url", "", "Headscale server URL (defaults to Tailscale)")
		}
		cmd.AddCommand(sub)
	}
	return cmd
}
