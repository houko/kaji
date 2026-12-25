//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func NewProfileCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "profile", Short: "Manage reusable session profiles"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List session profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListProfiles(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, p := range list {
					fmt.Printf("%-18s %-10s %-12s %s\n", p.ID, p.Provider, p.Mode, p.Name)
				}
			})
			return nil
		},
	})
	cmd.AddCommand(profileEditCommands()...)
	return cmd
}
