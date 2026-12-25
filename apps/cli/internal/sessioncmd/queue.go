//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionQueueCmd manages the messages that wait for a busy session's turn to end.
func newSessionQueueCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "queue", Short: "Manage the messages waiting for a busy session"}
	// withQueue runs fn on the resolved session and prints the queue it leaves.
	withQueue := func(ref string, fn func(ctx context.Context, cl *client.Client, a protocol.SessionSnapshot) (protocol.SessionSnapshot, error)) error {
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			a, err := cmdutil.ResolveSession(ctx, cl, ref)
			if err != nil {
				return err
			}
			if a, err = fn(ctx, cl, a); err != nil {
				return err
			}
			cmdutil.PrintOutput(a.QueuedMessages, func() { printQueue(a.QueuedMessages) })
			return nil
		})
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "ls <session-id>",
			Short: "List a session's queued messages in the order they will be sent",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withQueue(args[0], func(_ context.Context, _ *client.Client, a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
					return a, nil
				})
			},
		},
		&cobra.Command{
			Use:   "rm <session-id> <message-id>",
			Short: "Withdraw a queued message",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withQueue(args[0], func(ctx context.Context, cl *client.Client, a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
					return cl.RemoveQueuedMessage(ctx, a.ID, args[1])
				})
			},
		},
		&cobra.Command{
			Use:   "reorder <session-id> <message-id>...",
			Short: "Send these queued messages first, in this order; the others keep theirs",
			Args:  cobra.MinimumNArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withQueue(args[0], func(ctx context.Context, cl *client.Client, a protocol.SessionSnapshot) (protocol.SessionSnapshot, error) {
					current := make([]string, len(a.QueuedMessages))
					for i, q := range a.QueuedMessages {
						current[i] = q.ID
					}
					for _, id := range args[1:] {
						if !slices.Contains(current, id) {
							return a, fmt.Errorf("queued message %q not found", id)
						}
					}
					return cl.ReorderQueue(ctx, protocol.QueueReorderRequest{SessionID: a.ID, ExpectedIDs: current, MessageIDs: args[1:]})
				})
			},
		},
		&cobra.Command{
			Use:   "send-now <session-id> <message-id>",
			Short: "Send a queued message now, stopping the running turn",
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					a, err := cmdutil.ResolveSession(ctx, cl, args[0])
					if err != nil {
						return err
					}
					if _, err := cl.SendQueuedMessageNow(ctx, a.ID, args[1]); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string]any{"sessionId": a.ID, "messageId": args[1], "status": "sent"}, func() { fmt.Printf("Sent %s to %s\n", args[1], a.ID) })
					return nil
				})
			},
		},
	)
	return cmd
}

func printQueue(queue []protocol.QueuedMessage) {
	if len(queue) == 0 {
		fmt.Println("No queued messages.")
		return
	}
	rows := make([][]string, len(queue))
	for i, q := range queue {
		from := "user"
		if q.Source != nil {
			from = cmdutil.FirstNonEmpty(q.Source.Title, q.Source.SessionID, q.Source.Kind)
		}
		text := cmdutil.OneLine(q.Text, 80)
		if n := len(q.Attachments); n > 0 {
			text += fmt.Sprintf(" (+%d attachments)", n)
		}
		rows[i] = []string{q.ID, from, max(time.Since(q.CreatedAt), 0).Truncate(time.Second).String(), text}
	}
	cmdutil.PrintTable([]string{"MESSAGE ID", "FROM", "WAITING", "MESSAGE"}, rows)
}
