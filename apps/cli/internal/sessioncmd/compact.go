//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionCompactCmd compacts a session's provider context natively, or starts it fresh with a chat-history handoff.
func newSessionCompactCmd() *cobra.Command {
	var instructions string
	var handoff bool
	cmd := &cobra.Command{
		Use:   "compact <session-id>",
		Short: "Compact a session's context with its provider's native /compact, after its running turn if it is busy",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if handoff && instructions != "" {
				return errors.New("--instructions applies to a native compaction, not to --handoff")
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
			resp, err := cl.CompactSession(ctx, protocol.SessionCompactRequest{SessionID: a.ID, Instructions: instructions, Handoff: handoff})
			if err != nil {
				return err
			}
			if resp.Unsupported {
				return fmt.Errorf("%s: this provider cannot compact natively; run again with --handoff to start a fresh session with the chat history", a.ID)
			}
			status := "compacting"
			switch {
			case handoff:
				status = "handoff"
			case len(resp.Session.QueuedMessages) > 0 && resp.Session.QueuedMessages[0].Source != nil && resp.Session.QueuedMessages[0].Source.Kind == protocol.SessionMessageKindCompaction:
				status = "queued"
			}
			cmdutil.PrintOutput(map[string]any{"sessionId": a.ID, "status": status}, func() {
				switch status {
				case "handoff":
					fmt.Printf("%s starts a fresh session with its chat history on the next message\n", a.ID)
				case "queued":
					fmt.Printf("%s compacts its context once the running turn ends\n", a.ID)
				default:
					fmt.Printf("Compacting %s\n", a.ID)
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&instructions, "instructions", "", "What the summary must keep (Claude Code, Pi and OMP use it)")
	cmd.Flags().BoolVar(&handoff, "handoff", false, "Start a fresh session seeded with the chat history, for providers that cannot compact natively")
	return cmd
}
