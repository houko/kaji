//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionLaterCmd manages the messages that wait for a chosen time.
func newSessionLaterCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "later", Short: "Send messages to a session at a chosen time"}

	var at, prompt, promptFile string
	var attach cmdutil.AttachFlags
	add := &cobra.Command{
		Use:   "add <session-id> [message] --at <time>",
		Short: "Keep a message on the host and send it at a time, also after a restart",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			sendAt, err := parseSendAt(at, time.Now())
			if err != nil {
				return err
			}
			files, err := attach.Read()
			if err != nil {
				return err
			}
			text, err := readPromptInput(args[1:], prompt, promptFile, len(files) > 0)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout+cmdutil.UploadTimeout(files), func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				attachments, err := cmdutil.Upload(ctx, cl, a.Cwd, files)
				if err != nil {
					return err
				}
				if a, err = cl.SendLater(ctx, protocol.LaterAddRequest{SessionID: a.ID, Text: text, Attachments: attachments, SendAt: sendAt}); err != nil {
					return err
				}
				printLater(a.LaterMessages)
				return nil
			})
		},
	}
	add.Flags().StringVar(&at, "at", "", "When to send it: a duration such as 90m, 3h or 1d, a time today or tomorrow such as 18:30, or an RFC 3339 timestamp")
	add.Flags().StringVar(&prompt, "prompt", "", "Message text")
	add.Flags().StringVar(&promptFile, "prompt-file", "", "Read the message from a UTF-8 text file")
	attach.Bind(add.Flags())

	change := func(use, short, action string) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <session-id> <message-id>",
			Short: short,
			Args:  cobra.ExactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					a, err := cmdutil.ResolveSession(ctx, cl, args[0])
					if err != nil {
						return err
					}
					if a, err = cl.ChangeLater(ctx, protocol.LaterChangeRequest{SessionID: a.ID, MessageID: args[1], Action: action}); err != nil {
						return err
					}
					printLater(a.LaterMessages)
					return nil
				})
			},
		}
	}
	cmd.AddCommand(add,
		&cobra.Command{
			Use:   "ls <session-id>",
			Short: "List the messages that wait for their time",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					a, err := cmdutil.ResolveSession(ctx, cl, args[0])
					if err != nil {
						return err
					}
					printLater(a.LaterMessages)
					return nil
				})
			},
		},
		change("rm", "Withdraw a message", protocol.LaterWithdraw),
		change("send-now", "Send a message without waiting for its time", protocol.LaterSendNow),
	)
	return cmd
}

// parseSendAt reads a duration from now, a clock time, which is tomorrow's when today's has passed, or a timestamp.
func parseSendAt(raw string, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("--at is required, such as --at 2h or --at 18:30")
	}
	if d, err := protocol.ParseDuration(raw); err == nil {
		return now.Add(d), nil
	}
	if c, err := time.Parse("15:04", raw); err == nil {
		t := time.Date(now.Year(), now.Month(), now.Day(), c.Hour(), c.Minute(), 0, 0, now.Location())
		if !t.After(now) {
			t = time.Date(now.Year(), now.Month(), now.Day()+1, c.Hour(), c.Minute(), 0, 0, now.Location())
		}
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("--at must be a duration such as 2h, a time such as 18:30 or an RFC 3339 timestamp: %w", err)
	}
	return t, nil
}

func printLater(msgs []protocol.LaterMessage) {
	if msgs == nil {
		msgs = []protocol.LaterMessage{}
	}
	cmdutil.PrintOutput(msgs, func() {
		if len(msgs) == 0 {
			fmt.Println("No messages wait for their time.")
			return
		}
		rows := make([][]string, len(msgs))
		for i, m := range msgs {
			text := cmdutil.OneLine(m.Text, 80)
			if n := len(m.Attachments); n > 0 {
				text += fmt.Sprintf(" (+%d attachments)", n)
			}
			when := m.SendAt.Local().Format("2006-01-02 15:04")
			if m.Error != "" {
				when = "not sent: " + cmdutil.OneLine(m.Error, 60)
			}
			rows[i] = []string{m.ID, when, text}
		}
		cmdutil.PrintTable([]string{"MESSAGE ID", "SENDS AT", "MESSAGE"}, rows)
	})
}
