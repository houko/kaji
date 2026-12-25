//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewPushCmd manages where the daemon sends its notifications when no Kaji window shows them: paired phones and webhooks.
func NewPushCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "push", Short: "Manage the phones and webhooks the daemon sends notifications to"}
	cmd.AddCommand(newPushListCmd(), newPushAddCmd(), newPushRemoveCmd(), newPushTestCmd())
	return cmd
}

// shortToken shows enough of a push token to tell devices apart, without printing a whole one to the terminal.
func shortToken(token string) string {
	r := []rune(token)
	if len(r) <= 24 {
		return token
	}
	return string(r[:24]) + "…"
}

func newPushListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List push devices",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListPushDevices(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, d := range list {
						rows[i] = []string{shortToken(d.Token), cmdutil.OrDash(d.DeviceName), d.Platform, cmdutil.OrDash(d.EndpointURL), d.RegisteredAt.Local().Format(time.DateTime)}
					}
					cmdutil.PrintTable([]string{"TOKEN", "NAME", "PLATFORM", "WEBHOOK", "REGISTERED"}, rows)
				})
				return nil
			})
		},
	}
}

func newPushAddCmd() *cobra.Command {
	var name, token string
	cmd := &cobra.Command{
		Use:   "add <webhook-url>",
		Short: "Send notifications to a webhook; phones register themselves when they pair",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			u, err := url.Parse(args[0])
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return errors.New("the webhook must be an http:// or https:// URL")
			}
			if token == "" {
				token = "webhook-" + uuid.NewString()[:8]
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListPushDevices(ctx)
				if err != nil {
					return err
				}
				for _, d := range list {
					if d.Token == token {
						return fmt.Errorf("a push device with the token %s exists already", shortToken(token))
					}
				}
				d, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: token, Platform: "webhook", DeviceName: name, EndpointURL: args[0]})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(d, func() { fmt.Printf("Added webhook %s\n", d.Token) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Name shown in the list")
	cmd.Flags().StringVar(&token, "device-token", "", "Token sent with every notification, so the receiver knows it is yours (default: a new one)")
	return cmd
}

func newPushRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <token|name>",
		Short: "Stop sending notifications to a device; a token may be cut short",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListPushDevices(ctx)
				if err != nil {
					return err
				}
				d, err := matchPushDevice(list, args[0])
				if err != nil {
					return err
				}
				if err := cl.UnregisterPushDevice(ctx, d.Token); err != nil {
					return err
				}
				cmdutil.PrintDone("removed", d.Token, "Removed "+cmdutil.FirstNonEmpty(d.DeviceName, shortToken(d.Token)))
				return nil
			})
		},
	}
}

// matchPushDevice finds the device ref names: its token, its name, or the beginning of its token.
func matchPushDevice(list []protocol.PushDevice, ref string) (protocol.PushDevice, error) {
	ref = strings.TrimSuffix(strings.TrimSpace(ref), "…")
	if ref == "" {
		return protocol.PushDevice{}, errors.New("name a push device by its token or name")
	}
	for _, match := range []func(protocol.PushDevice) bool{
		func(d protocol.PushDevice) bool { return d.Token == ref },
		func(d protocol.PushDevice) bool { return strings.EqualFold(d.DeviceName, ref) },
		func(d protocol.PushDevice) bool { return strings.HasPrefix(d.Token, ref) },
	} {
		var found []protocol.PushDevice
		for _, d := range list {
			if match(d) {
				found = append(found, d)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return protocol.PushDevice{}, fmt.Errorf("%q matches %d push devices; use the whole token", ref, len(found))
		}
	}
	return protocol.PushDevice{}, fmt.Errorf("push device not found: %s", ref)
}

func newPushTestCmd() *cobra.Command {
	var title, body string
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Send a test notification to every push device",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				sent, err := cl.TestPushNotification(ctx, title, body)
				if err != nil {
					return err
				}
				list, err := cl.ListPushDevices(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]int{"sent": sent, "devices": len(list)}, func() { fmt.Printf("Sent to %d of %d device(s)\n", sent, len(list)) })
				if sent < len(list) {
					return fmt.Errorf("%d device(s) did not take the notification", len(list)-sent)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Title to send")
	cmd.Flags().StringVar(&body, "body", "", "Text to send")
	return cmd
}
