//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var kajiAgentAPIs = []string{protocol.KajiAgentAPIChat, protocol.KajiAgentAPIResponses, protocol.KajiAgentAPIAnthropic, protocol.KajiAgentAPIGateway}

// newProviderConfigureCmd shows or changes the service a provider reaches instead of running a program: the model service of Kaji's own agent, or an NSGo Bot. Secrets come from stdin or a prompt that does not echo, and the daemon never sends them back.
func newProviderConfigureCmd() *cobra.Command {
	var api, serviceURL, address string
	var key, removeKey, accessCode bool
	cmd := &cobra.Command{
		Use:   "configure <provider>",
		Short: "Show or set the model service of Kaji's own agent (kaji), or the address of an NSGo Bot",
		Long: `Show or set the service behind a provider that needs no program on this host.

Kaji's own agent works with any OpenAI or Anthropic compatible model service, also a local one that needs no key:
  kaji provider configure kaji --api anthropic --key < key.txt
  kaji provider configure kaji --url http://127.0.0.1:11434/v1

An NSGo Bot is added with "kaji provider acp add nsgo-bot" first. Its access code is what "nsgo-bot-server connect" prints on the bot's computer:
  kaji provider configure nsgo-bot --address bot.example.com --access-code < code.txt`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			serviceFlags := changed("api") || changed("url") || key || removeKey
			botFlags := changed("address") || accessCode
			switch {
			case changed("api") && !slices.Contains(kajiAgentAPIs, api):
				return fmt.Errorf("unknown --api %q (use %s)", api, strings.Join(kajiAgentAPIs, ", "))
			case key && removeKey:
				return errors.New("pass either --key or --remove-key")
			case changed("address") && strings.TrimSpace(address) == "":
				return errors.New("--address cannot be empty")
			}
			serviceURL = strings.TrimSpace(serviceURL)
			if serviceURL != "" {
				if u, err := url.Parse(serviceURL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
					return errors.New("--url must start with http:// or https://")
				}
			}
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := cmdutil.FindProvider(ctx, cl, args[0])
				if err != nil {
					return err
				}
				switch {
				case !p.NeedsNoProgram():
					return fmt.Errorf("%s runs a program of its own and has no service to configure", p.Provider)
				case p.IsKajiAgent() && botFlags:
					return errors.New("--address and --access-code belong to an NSGo Bot; Kaji's own agent takes --api, --url and --key")
				case p.IsNSGoBot() && serviceFlags:
					return errors.New("--api, --url and --key belong to Kaji's own agent; an NSGo Bot takes --address and --access-code")
				}
				if !serviceFlags && !botFlags {
					cfg, err := cl.GetDaemonConfig(ctx)
					if err != nil {
						return err
					}
					printProviderService(p, cfg.Providers[p.Provider])
					return nil
				}
				secret := ""
				if key || accessCode {
					name := "the API key"
					if accessCode {
						name = "the access code"
					}
					if secret, err = readSecretValue(os.Stdin, os.Stderr, name); err != nil {
						return err
					}
					if secret = strings.TrimSpace(secret); secret == "" {
						return fmt.Errorf("%s is empty", name)
					}
				}
				// Read after the prompt, so a change made in the app meanwhile is kept.
				cfg, err := cl.GetDaemonConfig(ctx)
				if err != nil {
					return err
				}
				conf := cfg.Providers[p.Provider]
				before := conf.Options
				conf.Options = maps.Clone(conf.Options)
				if conf.Options == nil {
					conf.Options = make(map[string]any)
				}
				if changed("api") {
					conf.Options[protocol.KajiAgentOptionAPI] = api
				}
				if changed("url") {
					delete(conf.Options, protocol.KajiAgentOptionBaseURL)
					if serviceURL != "" {
						conf.Options[protocol.KajiAgentOptionBaseURL] = serviceURL
					}
				}
				if changed("address") {
					conf.Options[protocol.NSGoBotOptionAddress] = strings.TrimSpace(address)
				}
				movedService := p.IsKajiAgent() && kajiServiceOrigin(before) != kajiServiceOrigin(conf.Options)
				switch {
				case accessCode:
					conf.Env = map[string]string{protocol.NSGoBotAccessEnv: secret}
				case key || removeKey || movedService:
					// The saved key belongs to the service it was entered for, so another service does not get it.
					conf.Env = map[string]string{protocol.KajiAgentAPIKeyEnv: secret}
				}
				if cfg.Providers == nil {
					cfg.Providers = make(map[string]protocol.ProviderUserConf)
				}
				cfg.Providers[p.Provider] = conf
				if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
					return err
				}
				if movedService && !key && !removeKey && conf.HasSecret {
					fmt.Fprintln(os.Stderr, "The service changed, so a saved API key was removed; pass --key if the new one needs a key.")
				}
				if p.IsKajiAgent() && secret == "" && (removeKey || movedService) && providerOption(conf.Options, protocol.KajiAgentOptionBaseURL) == "" {
					// Neither a key nor a URL is left, so there is no service to ask.
					if p, err = cmdutil.FindProvider(ctx, cl, p.Provider); err != nil {
						return err
					}
					printProviderService(p, cfg.Providers[p.Provider])
					return nil
				}
				if p, err = cl.RefreshProvider(ctx, p.Provider); err != nil {
					return fmt.Errorf("saved, but the service does not answer: %w", err)
				}
				printProviderService(p, cfg.Providers[p.Provider])
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&api, "api", "", "Protocol of the model service: "+strings.Join(kajiAgentAPIs, ", ")+" (gateway picks it by model name)")
	f.StringVar(&serviceURL, "url", "", "Base URL of the model service (empty: the vendor's own)")
	f.BoolVar(&key, "key", false, "Read the API key from stdin or a prompt that does not echo")
	f.BoolVar(&removeKey, "remove-key", false, "Forget the saved API key")
	f.StringVar(&address, "address", "", "Host name or IP address of the NSGo Bot")
	f.BoolVar(&accessCode, "access-code", false, "Read the NSGo Bot's access code from stdin or a prompt that does not echo")
	return cmd
}

func providerOption(options map[string]any, name string) string {
	value, _ := options[name].(string)
	return strings.TrimSpace(value)
}

// kajiServiceOrigin is where Kaji's own agent sends its API key with these options.
func kajiServiceOrigin(options map[string]any) string {
	raw := providerOption(options, protocol.KajiAgentOptionBaseURL)
	if raw == "" {
		if providerOption(options, protocol.KajiAgentOptionAPI) == protocol.KajiAgentAPIAnthropic {
			return "https://api.anthropic.com"
		}
		return "https://api.openai.com"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func printProviderService(p protocol.ProviderSnapshotEntry, conf protocol.ProviderUserConf) {
	out := map[string]any{"provider": p.Provider, "status": p.Status, "models": len(p.Models)}
	if msg := cmdutil.FirstNonEmpty(p.Error, p.CatalogError); msg != "" {
		out["error"] = msg
	}
	line := "address " + cmdutil.OrDash(providerOption(conf.Options, protocol.NSGoBotOptionAddress))
	if p.IsNSGoBot() {
		out["address"] = providerOption(conf.Options, protocol.NSGoBotOptionAddress)
	} else {
		api := cmdutil.FirstNonEmpty(providerOption(conf.Options, protocol.KajiAgentOptionAPI), protocol.KajiAgentAPIChat)
		service := cmdutil.FirstNonEmpty(providerOption(conf.Options, protocol.KajiAgentOptionBaseURL), kajiServiceOrigin(conf.Options))
		out["api"], out["url"] = api, service
		line = api + " at " + service
	}
	cmdutil.PrintOutput(out, func() {
		fmt.Printf("%s: %s, %s, %d models\n", p.Provider, p.Status, line, len(p.Models))
		if msg, ok := out["error"]; ok {
			fmt.Printf("  %s\n", msg)
		}
	})
}

var verifyReasons = map[string]string{
	protocol.VerifyUnavailable: "it is unknown, switched off, not installed or not set up",
	protocol.VerifyModel:       "it does not offer that model",
	protocol.VerifyTimeout:     "it did not answer in time",
	protocol.VerifyFailed:      "the check failed; it may be signed out or its service unreachable",
	protocol.VerifyUnexpected:  "it answered something else than asked for",
}

func newProviderVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify <provider>[/model]",
		Short: "Check that a provider really answers, with one short prompt that counts toward its usage",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider, model := cmdutil.SplitProviderModel(args[0])
			return cmdutil.WithClient(75*time.Second, func(ctx context.Context, cl *client.Client) error {
				if _, err := cmdutil.FindProvider(ctx, cl, provider); err != nil {
					return err
				}
				if provider == "demo" {
					return errors.New("demo is Kaji's built-in demo agent, which has no service to check")
				}
				res, err := cl.VerifyProvider(ctx, provider, model)
				if err != nil {
					return err
				}
				if !res.Connected {
					return fmt.Errorf("%s is not usable: %s", args[0], cmdutil.FirstNonEmpty(verifyReasons[res.Reason], res.Reason))
				}
				cmdutil.PrintOutput(map[string]any{"provider": provider, "model": model, "connected": true}, func() { fmt.Printf("%s answers\n", args[0]) })
				return nil
			})
		},
	}
}
