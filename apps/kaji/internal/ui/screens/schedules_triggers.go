package screens

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// presetEventOnly is the cadence choice of a schedule that only its webhook or PR trigger starts (Cindy's manual schedules).
const presetEventOnly = "events"

// triggerForm is the webhook and PR trigger part of the schedule dialog. endpoint is the saved schedule's webhook endpoint, and secret holds its signing secret for as long as the dialog shows it after the one reveal.
type triggerForm struct {
	webhook        *core.Signal[string] // preset id; "" turns the webhook off
	webhookEvents  *core.Signal[string]
	webhookMaxRuns *core.Signal[string]
	prURL          *core.Signal[string]
	prChange       *core.Signal[string]
	endpoint       *core.Signal[*protocol.WebhookEndpoint]
	secret         *core.Signal[string]
	// senderSecret is the secret a sender made (protocol.WebhookSenderSecret), which saving the dialog stores.
	senderSecret *core.Signal[string]
	deliveries   *core.Signal[[]protocol.WebhookDelivery]
	testing      *core.Signal[bool]
	// endpointWanted is the endpoint the dialog last asked for, so a reply that arrives after the dialog moved to another schedule is dropped.
	endpointWanted string
}

func newTriggerForm(cx *core.Scope) triggerForm {
	return triggerForm{
		webhook:        core.NewSignal(cx, ""),
		webhookEvents:  core.NewSignal(cx, ""),
		webhookMaxRuns: core.NewSignal(cx, ""),
		prURL:          core.NewSignal(cx, ""),
		prChange:       core.NewSignal(cx, protocol.PRChangeAny),
		endpoint:       core.NewSignal[*protocol.WebhookEndpoint](cx, nil),
		secret:         core.NewSignal(cx, ""),
		senderSecret:   core.NewSignal(cx, ""),
		deliveries:     core.NewSignalFunc(cx, []protocol.WebhookDelivery(nil), nil),
		testing:        core.NewSignal(cx, false),
	}
}

func (f *triggerForm) resetTriggers() {
	f.webhook.Set("")
	f.webhookEvents.Set("")
	f.webhookMaxRuns.Set("")
	f.prURL.Set("")
	f.prChange.Set(protocol.PRChangeAny)
	f.endpoint.Set(nil)
	f.secret.Set("")
	f.senderSecret.Set("")
	f.deliveries.Set(nil)
	f.endpointWanted = ""
}

func (f *triggerForm) loadTriggers(sc protocol.Schedule) {
	f.resetTriggers()
	if w := sc.Webhook; w != nil {
		f.webhook.Set(w.Preset)
		f.webhookEvents.Set(strings.Join(w.Events, ", "))
		if w.MaxRuns > 0 {
			f.webhookMaxRuns.Set(strconv.Itoa(w.MaxRuns))
		}
	}
	if t := sc.PRTrigger; t != nil {
		f.prURL.Set(t.URL)
		f.prChange.Set(t.Change)
	}
}

// applyTriggers writes the trigger rows onto sc; an edited webhook keeps the endpoint the daemon gave it.
func (f *triggerForm) applyTriggers(sc *protocol.Schedule, maxRunsLabel string) error {
	var endpointID string
	if sc.Webhook != nil {
		endpointID = sc.Webhook.EndpointID
	}
	sc.Webhook = nil
	if preset := f.webhook.GetUntracked(); preset != "" {
		w := &protocol.ScheduleWebhookTrigger{EndpointID: endpointID, Preset: preset}
		for _, e := range strings.Split(f.webhookEvents.GetUntracked(), ",") {
			if e = strings.TrimSpace(e); e != "" {
				w.Events = append(w.Events, e)
			}
		}
		if raw := strings.TrimSpace(f.webhookMaxRuns.GetUntracked()); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 || n > protocol.WebhookMaxRunsLimit {
				return fmt.Errorf("%s: %q", maxRunsLabel, raw)
			}
			w.MaxRuns = n
		}
		sc.Webhook = w
	}
	sc.PRTrigger = nil
	if url := strings.TrimSpace(f.prURL.GetUntracked()); url != "" {
		sc.PRTrigger = &protocol.SchedulePRTrigger{URL: url, Change: f.prChange.GetUntracked()}
	}
	return nil
}

// triggerRowKeys are the trigger rows the dialog shows: the webhook switch with, once on, its filters, limit, address, secret and deliveries, then the pull request and, once given, which of its changes starts a run. log says whether the host keeps deliveries.
func (f *triggerForm) triggerRowKeys(editing, log bool) []string {
	keys := []string{"webhook"}
	if preset := f.webhook.Get(); preset != "" {
		keys = append(keys, "webhookEvents", "webhookMaxRuns")
		if editing {
			keys = append(keys, "webhookURL")
		}
		if protocol.WebhookSenderSecret(preset) {
			keys = append(keys, "webhookSenderSecret")
		} else if editing {
			keys = append(keys, "webhookSecret")
		}
		if editing && log {
			keys = append(keys, "webhookDeliveries")
		}
	}
	keys = append(keys, "prURL")
	if strings.TrimSpace(f.prURL.Get()) != "" {
		keys = append(keys, "prChange")
	}
	return keys
}

// loadEndpoint fetches the webhook endpoint of a saved schedule for the address and secret rows.
func (f *triggerForm) loadEndpoint(app *state.AppState, sc protocol.Schedule) {
	cl := app.Client()
	if cl == nil || sc.Webhook == nil || sc.Webhook.EndpointID == "" {
		return
	}
	id := sc.Webhook.EndpointID
	f.endpointWanted = id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		hooks, err := cl.ScheduleHooks(ctx)
		if err != nil {
			app.Scope.Post(func() { app.NotifyError(err.Error()) })
			return
		}
		for i := range hooks {
			if hooks[i].ID == id {
				ep := hooks[i]
				app.Scope.Post(func() {
					if f.endpointWanted == id {
						f.endpoint.Set(&ep)
					}
				})
			}
		}
	}()
}

// revealSecret asks the daemon for the endpoint's secret: the one reveal it allows, or a new secret when rotating.
func (f *triggerForm) revealSecret(app *state.AppState, rotate bool) {
	cl, ep := app.Client(), f.endpoint.GetUntracked()
	if cl == nil || ep == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		secret, err := cl.WebhookSecret(ctx, ep.ID, rotate)
		if err != nil {
			app.Scope.Post(func() { app.NotifyError(err.Error()) })
			return
		}
		app.Scope.Post(func() {
			if f.endpointWanted != ep.ID {
				return
			}
			shown := *ep
			shown.SecretRevealed = true
			f.endpoint.Set(&shown)
			f.secret.Set(secret.Secret)
		})
	}()
}

func monoValue(cx *core.Scope, testID string, value func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Text{
		TestID:      testID,
		ContentFunc: value,
		MaxLines:    2,
		Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
		StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
	}
}

func copyButton(cx *core.Scope, app *state.AppState, testID string, value func() string) core.Node {
	return motion.IconButton{
		TestID:    testID,
		Icon:      lucide.Copy,
		Size:      28,
		LabelFunc: func() string { return locales.ActionCopy(cx) },
		OnPress: func() {
			if v := value(); v != "" {
				cx.SetClipboard(v)
				app.NotifyInfo(locales.SchedulesWebhookCopied(cx))
			}
		},
	}
}

// triggerRows builds the trigger rows of the schedule dialog.
func (f *triggerForm) triggerRows(app *state.AppState) map[string]func(cx *core.Scope) core.Node {
	endpointURL := func() string {
		if ep := f.endpoint.Get(); ep != nil {
			return ep.URL()
		}
		return ""
	}
	return map[string]func(cx *core.Scope) core.Node{
		"webhook": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesWebhook(cx) },
				Control: formControl(motion.Select[string]{
					TestID: "sched-webhook",
					OptionsFunc: func() []ui.Option[string] {
						out := []ui.Option[string]{{Value: "", LabelFunc: func() string { return locales.SchedulesWebhookOff(cx) }}}
						for _, p := range protocol.WebhookPresets {
							if protocol.WebhookSenderSecret(p) && !app.ServerInfo.Get().Features.WebhookLog {
								continue
							}
							out = append(out, ui.Option[string]{Value: p, Label: protocol.WebhookPresetLabel(p)})
						}
						return out
					},
					Value:     f.webhook.Get,
					OnChange:  f.webhook.Set,
					LabelFunc: func() string { return locales.SchedulesWebhook(cx) },
					Style:     core.Style{Width: core.Pct(100)},
				}),
			}
		},
		"webhookEvents": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesWebhookEvents(cx) },
				Control:   formControl(motion.Input{TestID: "sched-webhook-events", Value: f.webhookEvents.Get, OnChange: f.webhookEvents.Set, Placeholder: "pull_request.opened, check_run.completed", LabelFunc: func() string { return locales.SchedulesWebhookEvents(cx) }}),
			}
		},
		"webhookMaxRuns": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc:  func() string { return locales.SchedulesWebhookMaxRuns(cx) },
				DetailFunc: func() string { return locales.SchedulesWebhookMaxRunsDetail(cx) },
				Control:    formControl(motion.Input{TestID: "sched-webhook-max-runs", Value: f.webhookMaxRuns.Get, OnChange: f.webhookMaxRuns.Set, Placeholder: "∞", LabelFunc: func() string { return locales.SchedulesWebhookMaxRuns(cx) }}),
			}
		},
		"webhookURL": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesWebhookURL(cx) },
				DetailFunc: func() string {
					switch ep := f.endpoint.Get(); {
					case ep == nil:
						return locales.SchedulesWebhookSaveFirst(cx)
					case ep.PublicURL == "":
						return locales.SchedulesWebhookLocalOnly(cx)
					}
					return ""
				},
				Below:   monoValue(cx, "sched-webhook-url", endpointURL),
				Control: copyButton(cx, app, "sched-webhook-url-copy", func() string { return endpointURL() }),
			}
		},
		"webhookSenderSecret": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesWebhookSecret(cx) },
				DetailFunc: func() string {
					return locales.SchedulesWebhookSenderSecret(cx, protocol.WebhookPresetLabel(f.webhook.Get()))
				},
				Control: formControl(motion.Input{
					TestID: "sched-webhook-sender-secret", Value: f.senderSecret.Get, OnChange: f.senderSecret.Set, Masked: true, NoAutoCorrect: true,
					PlaceholderFunc: func() string {
						if ep := f.endpoint.Get(); ep != nil && ep.Preset == f.webhook.Get() && ep.SecretRevealed {
							return locales.SchedulesWebhookSecretStored(cx)
						}
						return ""
					},
					LabelFunc: func() string { return locales.SchedulesWebhookSecret(cx) },
				}),
			}
		},
		"webhookDeliveries": f.deliveriesRow(app),
		"webhookSecret": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesWebhookSecret(cx) },
				DetailFunc: func() string {
					switch ep := f.endpoint.Get(); {
					case f.secret.Get() != "":
						return locales.SchedulesWebhookSecretOnce(cx)
					case ep != nil && ep.SecretRevealed:
						return locales.SchedulesWebhookSecretShown(cx)
					}
					return ""
				},
				Below: core.Show{
					When: func() bool { return f.secret.Get() != "" },
					Then: func(cx *core.Scope) core.Node { return monoValue(cx, "sched-webhook-secret", f.secret.Get) },
				},
				Control: core.View{
					Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
					Children: []core.Node{
						core.Show{
							When: func() bool { return f.secret.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return copyButton(cx, app, "sched-webhook-secret-copy", f.secret.GetUntracked)
							},
						},
						motion.Action{
							TestID: "sched-webhook-secret-btn",
							TextFunc: func() string {
								if ep := f.endpoint.Get(); ep != nil && ep.SecretRevealed {
									return locales.SchedulesWebhookRotate(cx)
								}
								return locales.SchedulesWebhookReveal(cx)
							},
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return f.endpoint.Get() == nil },
							OnPress: func() {
								ep := f.endpoint.GetUntracked()
								f.revealSecret(app, ep != nil && ep.SecretRevealed)
							},
						},
					},
				},
			}
		},
		"prURL": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesPRTrigger(cx) },
				Control:   formControl(motion.Input{TestID: "sched-pr-url", Value: f.prURL.Get, OnChange: f.prURL.Set, Placeholder: "https://github.com/owner/repo/pull/1", LabelFunc: func() string { return locales.SchedulesPRTrigger(cx) }}),
			}
		},
		"prChange": func(cx *core.Scope) core.Node {
			return motion.FormRow{
				TitleFunc: func() string { return locales.SchedulesPRChange(cx) },
				Control: formControl(motion.Select[string]{
					TestID: "sched-pr-change",
					Options: []ui.Option[string]{
						{Value: protocol.PRChangeAny, LabelFunc: func() string { return locales.SchedulesPRChangeAny(cx) }},
						{Value: protocol.PRChangeMerged, LabelFunc: func() string { return locales.SchedulesPRChangeMerged(cx) }},
						{Value: protocol.PRChangeReview, LabelFunc: func() string { return locales.SchedulesPRChangeReview(cx) }},
						{Value: protocol.PRChangeCI, LabelFunc: func() string { return locales.SchedulesPRChangeCI(cx) }},
					},
					Value:     f.prChange.Get,
					OnChange:  f.prChange.Set,
					LabelFunc: func() string { return locales.SchedulesPRChange(cx) },
					Style:     core.Style{Width: core.Pct(100)},
				}),
			}
		},
	}
}

// errNoTrigger is returned by the dialog for an event-only schedule without a trigger.
func errNoTrigger(cx *core.Scope) error { return errors.New(locales.SchedulesTriggerRequired(cx)) }

// scheduleTriggerMeta describes a schedule's triggers on its card, e.g. "Webhook: GitHub" and "PR: acme/widgets #42".
func scheduleTriggerMeta(cx *core.Scope, sc protocol.Schedule) []string {
	var parts []string
	if w := sc.Webhook; w != nil {
		parts = append(parts, locales.SchedulesTriggerWebhook(cx, protocol.WebhookPresetLabel(w.Preset)))
	}
	if t := sc.PRTrigger; t != nil {
		label := t.URL
		if ref, ok := protocol.ParseChangeRequestURL(t.URL); ok {
			label = ref.Label()
		}
		parts = append(parts, locales.SchedulesTriggerPR(cx, label))
	}
	return parts
}
