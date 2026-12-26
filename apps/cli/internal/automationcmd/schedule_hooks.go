//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// scheduleTriggerFlags are the webhook and PR trigger flags of schedule create/update.
type scheduleTriggerFlags struct {
	webhook, events, prURL, prChange string
	maxRuns                          int
	noWebhook                        bool
}

func (f *scheduleTriggerFlags) register(cmd *cobra.Command, update bool) {
	cmd.Flags().StringVar(&f.webhook, "webhook", "", "Start a run on each signed webhook delivery from this sender: "+strings.Join(protocol.WebhookPresets, ", "))
	cmd.Flags().StringVar(&f.events, "webhook-events", "", "Comma-separated events the webhook accepts, each event or event.action (e.g. pull_request.opened,check_run.completed); default all")
	cmd.Flags().IntVar(&f.maxRuns, "webhook-max-runs", 0, fmt.Sprintf("Pause the schedule after this many webhook runs (1-%d; 0: no limit)", protocol.WebhookMaxRunsLimit))
	prUsage := "Start a run when this pull or merge request changes"
	if update {
		prUsage += " (empty removes the trigger)"
	}
	cmd.Flags().StringVar(&f.prURL, "pr-trigger", "", prUsage)
	cmd.Flags().StringVar(&f.prChange, "pr-change", "", "Which PR change starts a run: "+strings.Join(protocol.PRChanges, ", ")+" (default any)")
	if update {
		cmd.Flags().BoolVar(&f.noWebhook, "no-webhook", false, "Remove the webhook trigger and its endpoint")
	}
}

// any reports whether a trigger flag was given.
func (f *scheduleTriggerFlags) any(changed func(string) bool) bool {
	for _, name := range []string{"webhook", "webhook-events", "webhook-max-runs", "pr-trigger", "pr-change", "no-webhook"} {
		if changed(name) {
			return true
		}
	}
	return false
}

// apply writes the given trigger flags into sc; flags that were not given leave that part unchanged.
func (f *scheduleTriggerFlags) apply(sc *protocol.Schedule, changed func(string) bool) error {
	if f.noWebhook {
		if changed("webhook") || changed("webhook-events") || changed("webhook-max-runs") {
			return errors.New("--no-webhook cannot be combined with other --webhook flags")
		}
		sc.Webhook = nil
	}
	if changed("webhook") {
		if !protocol.ValidWebhookPreset(f.webhook) {
			return fmt.Errorf("--webhook must be one of %s", strings.Join(protocol.WebhookPresets, ", "))
		}
		if sc.Webhook == nil {
			sc.Webhook = &protocol.ScheduleWebhookTrigger{}
		}
		sc.Webhook.Preset = f.webhook
	}
	if changed("webhook-events") || changed("webhook-max-runs") {
		if sc.Webhook == nil {
			return errors.New("--webhook-events and --webhook-max-runs need a --webhook sender")
		}
		if changed("webhook-events") {
			sc.Webhook.Events = nil
			for _, e := range strings.Split(f.events, ",") {
				if e = strings.TrimSpace(e); e != "" {
					sc.Webhook.Events = append(sc.Webhook.Events, e)
				}
			}
		}
		if changed("webhook-max-runs") {
			sc.Webhook.MaxRuns = f.maxRuns
		}
	}
	if changed("pr-trigger") {
		sc.PRTrigger = nil
		if strings.TrimSpace(f.prURL) != "" {
			sc.PRTrigger = &protocol.SchedulePRTrigger{URL: strings.TrimSpace(f.prURL), Change: protocol.PRChangeAny}
		}
	}
	if changed("pr-change") {
		if sc.PRTrigger == nil {
			return errors.New("--pr-change needs a --pr-trigger URL")
		}
		sc.PRTrigger.Change = f.prChange
	}
	return nil
}

func triggersLabel(sc protocol.Schedule) string {
	var parts []string
	if w := sc.Webhook; w != nil {
		label := "webhook " + w.Preset
		if len(w.Events) > 0 {
			label += " (" + strings.Join(w.Events, ", ") + ")"
		}
		if w.MaxRuns > 0 {
			label += fmt.Sprintf(" %d/%d runs", w.Dispatched, w.MaxRuns)
		}
		parts = append(parts, label)
	}
	if t := sc.PRTrigger; t != nil {
		parts = append(parts, "PR "+t.Change+" "+t.URL)
	}
	return strings.Join(parts, "; ")
}

// printNewWebhook shows a freshly created schedule's endpoint URL and its signing secret, which the daemon reveals only this once.
func printNewWebhook(ctx context.Context, cl *client.Client, sc protocol.Schedule) error {
	if sc.Webhook == nil {
		return nil
	}
	hooks, err := cl.ScheduleHooks(ctx)
	if err != nil {
		return err
	}
	for _, ep := range hooks {
		if ep.ID != sc.Webhook.EndpointID {
			continue
		}
		if protocol.WebhookSenderSecret(ep.Preset) {
			fmt.Printf("Webhook URL:    %s\n", ep.URL())
			fmt.Printf("%s makes the secret: `kaji schedule hooks --set-secret %s` reads it from the standard input.\n", protocol.WebhookPresetLabel(ep.Preset), ep.ID)
			continue
		}
		secret, err := cl.WebhookSecret(ctx, ep.ID, false)
		if err != nil {
			return err
		}
		fmt.Printf("Webhook URL:    %s\n", ep.URL())
		fmt.Printf("Webhook secret: %s\n", secret.Secret)
		fmt.Println("The secret is shown only once; `kaji schedule hooks --rotate " + ep.ID + "` replaces it.")
	}
	return nil
}

// requireWebhookLog refuses what an older daemon does not know.
func requireWebhookLog(cl *client.Client) error {
	if !cl.ServerInfo().Features.WebhookLog {
		return errors.New("this daemon is too old for that; update it first")
	}
	return nil
}

// webhookRefusalText says why a delivery was refused.
func webhookRefusalText(reason string) string {
	switch reason {
	case protocol.WebhookRefusedNoSecret:
		return "the sender's secret is not stored yet"
	case protocol.WebhookRefusedUnsigned:
		return "no signature"
	case protocol.WebhookRefusedSignature:
		return "the signature does not match"
	case protocol.WebhookRefusedStale:
		return "signed more than 5 minutes ago"
	case protocol.WebhookRefusedTooLarge:
		return "larger than 1 MiB"
	case protocol.WebhookRefusedRate:
		return "too many deliveries"
	case protocol.WebhookRefusedFull:
		return "too many events are waiting"
	case protocol.WebhookRefusedFailed:
		return "the run could not start"
	}
	return reason
}

func printWebhookLog(list []protocol.WebhookDelivery) {
	if len(list) == 0 {
		fmt.Println("No deliveries in the last week.")
		return
	}
	for _, d := range list {
		result := d.Result
		if d.Test {
			result = "test " + result
		}
		detail := d.Label()
		if d.Reason != "" {
			detail = strings.TrimPrefix(detail+": ", ": ") + webhookRefusalText(d.Reason)
		}
		if d.Count > 1 {
			detail += fmt.Sprintf(" (%d times)", d.Count)
		}
		fmt.Printf("%s  %-15s %d  %s\n", d.ReceivedAt.Local().Format("2006-01-02 15:04:05"), result, d.Status, detail)
	}
}

func printWebhookTest(t protocol.WebhookTest) {
	fmt.Printf("%s to %s\n", t.Event, t.URL)
	switch {
	case t.Reason != "":
		fmt.Println("refused: " + webhookRefusalText(t.Reason))
	case t.Arrived:
		fmt.Println(map[string]string{
			protocol.WebhookResultQueued:   "It arrived; a real delivery starts a run.",
			protocol.WebhookResultFiltered: "It arrived; the trigger does not accept this event.",
			protocol.WebhookResultIgnored:  "It arrived; the target is paused or has no webhook trigger.",
		}[t.Result])
	case t.Error != "":
		fmt.Println("It did not arrive: " + t.Error)
	default:
		fmt.Printf("It did not arrive: the address answered with status %d.\n", t.Status)
	}
}

func newScheduleHooksCmd() *cobra.Command {
	var reveal, rotate, setSecret, log, test, event string
	c := &cobra.Command{
		Use:   "hooks",
		Short: "List the webhook endpoints of schedules and workflows",
		Long: `List the webhook endpoints of schedules and workflows, show, rotate or store an endpoint's signing secret, read its latest deliveries, or send it a test delivery.

Senders POST to the endpoint URL and sign each delivery according to the endpoint's preset:
  github        X-Hub-Signature-256: sha256=<hex HMAC-SHA256 of the body>; event in X-GitHub-Event, delivery id in X-GitHub-Delivery
  gitlab-token  X-Gitlab-Token: <secret>; event from the body's object_kind, delivery id in X-Gitlab-Event-UUID
  stripe        Stripe-Signature, with the endpoint secret of the Stripe dashboard; event in the body's type, delivery id in its id
  slack         X-Slack-Signature, with the signing secret of the Slack app; event in the body's event.type, delivery id in event_id
  standard-webhooks  webhook-id, webhook-timestamp and webhook-signature as in the Standard Webhooks specification, also under Svix's header names, with the sender's whsec_ secret; event in the body's type
  generic-hmac  X-Webhook-Timestamp: <unix seconds, within 5 minutes> and X-Webhook-Signature: sha256=<hex HMAC-SHA256 of "<timestamp>.<body>">; event in X-Webhook-Event (or the body's event/type), delivery id in X-Webhook-Id (or the body's id)`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			given := 0
			for _, id := range []string{reveal, rotate, setSecret, log, test} {
				if id != "" {
					given++
				}
			}
			if given > 1 {
				return errors.New("specify at most one of --reveal, --rotate, --set-secret, --log or --test")
			}
			if event != "" && test == "" {
				return errors.New("--event needs --test")
			}
			var secret string
			if setSecret != "" {
				b, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 4096))
				if err != nil {
					return err
				}
				if secret = strings.TrimSpace(string(b)); secret == "" {
					return errors.New("the standard input holds no secret")
				}
			}
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				if setSecret != "" || log != "" || test != "" {
					if err := requireWebhookLog(cl); err != nil {
						return err
					}
				}
				switch {
				case setSecret != "":
					if err := cl.SetWebhookSecret(ctx, setSecret, secret); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string]string{"endpointId": setSecret}, func() { fmt.Println("Stored.") })
					return nil
				case log != "":
					list, err := cl.WebhookLog(ctx, log)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(list, func() { printWebhookLog(list) })
					return nil
				case test != "":
					res, err := cl.TestWebhook(ctx, test, event)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(res, func() { printWebhookTest(res) })
					return nil
				}
				if id := reveal + rotate; id != "" {
					secret, err := cl.WebhookSecret(ctx, id, rotate != "")
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(secret, func() { fmt.Println(secret.Secret) })
					return nil
				}
				hooks, err := cl.ScheduleHooks(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(hooks, func() {
					if len(hooks) == 0 {
						fmt.Println("No webhook endpoints.")
						return
					}
					fmt.Printf("%-28s %-26s %-18s %-8s %s\n", "ENDPOINT", "TARGET", "SENDER", "SECRET", "URL")
					for _, ep := range hooks {
						target := ep.TargetKind + ":" + ep.TargetID
						if ep.TargetName != "" {
							target = ep.TargetName
						}
						secret := "new"
						switch {
						case protocol.WebhookSenderSecret(ep.Preset) && ep.SecretRevealed:
							secret = "stored"
						case protocol.WebhookSenderSecret(ep.Preset):
							secret = "missing"
						case ep.SecretRevealed:
							secret = "shown"
						}
						fmt.Printf("%-28s %-26s %-18s %-8s %s\n", ep.ID, target, ep.Preset, secret, ep.URL())
					}
				})
				return nil
			})
		},
	}
	c.Flags().StringVar(&reveal, "reveal", "", "Print an endpoint's signing secret (works once)")
	c.Flags().StringVar(&rotate, "rotate", "", "Replace an endpoint's signing secret and print the new one")
	c.Flags().StringVar(&setSecret, "set-secret", "", "Store the signing secret that an endpoint's sender made, read from the standard input")
	c.Flags().StringVar(&log, "log", "", "List an endpoint's deliveries of the last week with what became of each")
	c.Flags().StringVar(&test, "test", "", "Send an endpoint a signed test delivery, which starts nothing, and say what a real one would do")
	c.Flags().StringVar(&event, "event", "", "Event of the --test delivery (default: the first one the trigger accepts)")
	return c
}
