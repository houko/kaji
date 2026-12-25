//go:build !js

package agentcmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func NewUsageCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show provider quota, token, and spend usage across all sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			snaps, err := cl.UsageSnapshot(ctx, refresh)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(snaps, func() {
				for _, u := range snaps {
					fmt.Printf("%-14s %-11s %5.1f%%  $%.4f  sessions=%d  %s\n",
						u.Label, u.Status, u.UsedPercent, u.CostUSD, u.Sessions, u.Plan)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Bypass cache and fetch fresh usage")
	cmdutil.AddOnFlag(cmd)
	return cmd
}
