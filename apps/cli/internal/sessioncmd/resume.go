//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newResumeCmd controls the continuation of a session stopped by its account usage limit.
func newResumeCmd() *cobra.Command {
	var atReset, now, cancelResume bool
	cmd := &cobra.Command{
		Use:   "resume <session-id>",
		Short: "Continue a session stopped by its account usage limit at reset (default), now, or cancel the continuation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			picked := 0
			for _, f := range []bool{atReset, now, cancelResume} {
				if f {
					picked++
				}
			}
			if picked > 1 {
				return errors.New("choose one of --at-reset, --now and --cancel")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			req := protocol.SessionUsageLimitSetRequest{SessionID: a.ID, ResumeNow: now}
			if !now {
				auto := !cancelResume
				req.AutoResume = &auto
			}
			a, err = cl.SetSessionUsageLimit(ctx, req)
			if err != nil {
				return err
			}
			status, resetAt := "resumed", ""
			if lim := a.UsageLimit; lim != nil {
				status = "canceled"
				if lim.AutoResume {
					status = "waiting"
				}
				if lim.ResetAt != nil {
					resetAt = lim.ResetAt.Local().Format(time.RFC3339)
				}
			}
			out := map[string]any{"sessionId": a.ID, "status": status, "resetAt": resetAt}
			cmdutil.PrintOutput(out, func() {
				switch status {
				case "waiting":
					fmt.Printf("%s continues when its usage limit resets at %s\n", a.ID, resetAt)
				case "canceled":
					fmt.Printf("%s no longer continues at reset\n", a.ID)
				default:
					fmt.Printf("Resumed %s\n", a.ID)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&atReset, "at-reset", false, "Continue automatically when the limit resets (default)")
	cmd.Flags().BoolVar(&now, "now", false, "Continue now")
	cmd.Flags().BoolVar(&cancelResume, "cancel", false, "Cancel the continuation at reset")
	return cmd
}
