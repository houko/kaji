//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSubagentsDismissCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dismiss <session-id> <subagent-id>...",
		Short: "Hide finished provider subagents from a session's list (ls --all still shows them)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if _, err := cl.DismissProviderSubagents(ctx, a.ID, args[1:]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"sessionId": a.ID, "dismissedSubagentIds": args[1:]}, func() {
					fmt.Printf("Dismissed %s\n", strings.Join(args[1:], ", "))
				})
				return nil
			})
		},
	}
}

// newSubagentsModelCmd shows or changes what a session runs that another session starts without naming a provider, model or profile.
func newSubagentsModelCmd() *cobra.Command {
	var thinking string
	var inherit bool
	cmd := &cobra.Command{
		Use:   "model [provider[/model]]",
		Short: "Show or choose the model subagents run on this daemon (--inherit: the same as the session that starts them)",
		Long:  "Show or choose the model of every session another session starts on this daemon without naming a provider, model or profile. While the chosen provider is off or not installed, subagents run what the session that starts them runs.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if inherit && (len(args) > 0 || cmd.Flags().Changed("thinking")) {
				return errors.New("--inherit cannot be combined with a model or --thinking")
			}
			if len(args) == 0 && cmd.Flags().Changed("thinking") {
				return errors.New("--thinking needs a provider and model")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				// The check can wait for the provider to report its models, so it comes before the settings are read: they are written back as a whole, with what others changed meanwhile.
				var want protocol.ChildSessionModel
				if len(args) == 1 {
					var err error
					if want, err = childSessionModel(ctx, cl, args[0], strings.TrimSpace(thinking)); err != nil {
						return err
					}
				}
				cfg, err := cl.GetDaemonConfig(ctx)
				if err != nil {
					return err
				}
				if inherit || len(args) == 1 {
					cfg.ChildSessionModel = want
					if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
						return err
					}
					if cfg.ChildSessionModel != want {
						return errors.New("the daemon did not keep the subagent model; it is too old for this setting")
					}
				}
				m := cfg.ChildSessionModel
				cmdutil.PrintOutput(m, func() {
					if m.Provider == "" {
						fmt.Println("Subagents run the model of the session that starts them.")
						return
					}
					fmt.Printf("Subagents run %s, model %s, thinking %s.\n", m.Provider, cmdutil.FirstNonEmpty(m.Model, "default"), cmdutil.FirstNonEmpty(m.ThinkingOption, "default"))
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&thinking, "thinking", "", "Thinking option ID (see kaji provider models --thinking)")
	cmd.Flags().BoolVar(&inherit, "inherit", false, "Run what the session that starts a subagent runs")
	return cmd
}

func childSessionModel(ctx context.Context, cl *client.Client, ref, thinking string) (protocol.ChildSessionModel, error) {
	provider, model := cmdutil.SplitProviderModel(ref)
	p, err := cmdutil.FindProvider(ctx, cl, provider)
	if err != nil {
		return protocol.ChildSessionModel{}, err
	}
	if _, err := cmdutil.CheckProviderChoice(ctx, cl, p, cmdutil.ProviderChoice{Model: model, Thinking: thinking}); err != nil {
		return protocol.ChildSessionModel{}, err
	}
	if !p.Enabled || p.Status != protocol.ProviderStatusReady {
		fmt.Fprintf(os.Stderr, "Warning: %s is not ready (%s), so subagents run what the session that starts them runs until it is.\n", p.Provider, p.Status)
	}
	return protocol.ChildSessionModel{Provider: p.Provider, Model: model, ThinkingOption: thinking}, nil
}
