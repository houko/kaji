//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// newDaemonBusyCmd shows the work a daemon restart would cut short: running turns, schedule runs, workflow runs and session moves block it; terminals and the turns in worker processes survive it.
func newDaemonBusyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "busy",
		Short: "Show the work a daemon restart would interrupt",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			b, err := cl.DaemonBusy(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(b, func() {
				if b.Busy {
					fmt.Printf("Busy: %s\n", strings.Join(b.Reasons, ", "))
				} else {
					fmt.Println("Idle: a restart interrupts no session work")
				}
				for _, w := range b.Work {
					title := w.Title
					if title == "" {
						title = w.ID
					}
					fmt.Printf("  %-9s %s\n", w.Kind, title)
				}
				if b.PendingPermissions > 0 {
					fmt.Printf("Waiting for permission: %d\n", b.PendingPermissions)
				}
				if b.DetachedTurns > 0 {
					fmt.Printf("Session turns (kept across a restart): %d\n", b.DetachedTurns)
				}
				fmt.Printf("Terminals (kept across a restart): %d\n", b.Terminals)
				if b.PreparingRestart {
					fmt.Println("Preparing to restart: new work waits until the restart")
				}
			})
			return nil
		},
	}
}
