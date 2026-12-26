package screens

import (
	"context"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shownDeliveries is how many of an endpoint's latest deliveries the dialog lists.
const shownDeliveries = 6

// loadDeliveries fetches the latest deliveries of the endpoint the dialog shows.
func (f *triggerForm) loadDeliveries(app *state.AppState, id string) {
	cl := app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := cl.WebhookLog(ctx, id)
		if err != nil {
			app.Scope.Post(func() { app.NotifyError(err.Error()) })
			return
		}
		app.Scope.Post(func() {
			if f.endpointWanted == id {
				f.deliveries.Set(list[:min(len(list), shownDeliveries)])
			}
		})
	}()
}

// canTest reports whether a test delivery can be signed: the schedule is saved with the sender the form shows, and a sender that makes the secret has given it.
func (f *triggerForm) canTest() bool {
	ep := f.endpoint.Get()
	return ep != nil && ep.Preset == f.webhook.Get() && (ep.SecretRevealed || !protocol.WebhookSenderSecret(ep.Preset)) && !f.testing.Get()
}

// testDelivery has the host send the endpoint a delivery that starts nothing. One that arrives shows in the list; one that does not is told.
func (f *triggerForm) testDelivery(cx *core.Scope, app *state.AppState) {
	cl, ep := app.Client(), f.endpoint.GetUntracked()
	if cl == nil || ep == nil {
		return
	}
	f.testing.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := cl.TestWebhook(ctx, ep.ID, "")
		app.Scope.Post(func() {
			f.testing.Set(false)
			switch {
			case err != nil:
				app.NotifyError(err.Error())
			case res.Reason != "":
				app.NotifyError(webhookRefusal(cx, res.Reason))
			case !res.Arrived && res.Error != "":
				app.NotifyError(locales.SchedulesWebhookTestLost(cx, res.Error))
			case !res.Arrived:
				app.NotifyError(locales.SchedulesWebhookTestLost(cx, "HTTP "+strconv.Itoa(res.Status)))
			}
		})
	}()
}

func webhookRefusal(cx *core.Scope, reason string) string {
	switch reason {
	case protocol.WebhookRefusedNoSecret:
		return locales.SchedulesRefusedNoSecret(cx)
	case protocol.WebhookRefusedUnsigned:
		return locales.SchedulesRefusedUnsigned(cx)
	case protocol.WebhookRefusedSignature:
		return locales.SchedulesRefusedSignature(cx)
	case protocol.WebhookRefusedStale:
		return locales.SchedulesRefusedStale(cx)
	case protocol.WebhookRefusedTooLarge:
		return locales.SchedulesRefusedTooLarge(cx)
	case protocol.WebhookRefusedRate:
		return locales.SchedulesRefusedRate(cx)
	case protocol.WebhookRefusedFull:
		return locales.SchedulesRefusedFull(cx)
	case protocol.WebhookRefusedFailed:
		return locales.SchedulesRefusedFailed(cx)
	}
	return reason
}

// deliveryBadge labels what became of a delivery.
func deliveryBadge(cx *core.Scope, d protocol.WebhookDelivery) (string, ui.BadgeVariant) {
	switch d.Result {
	case protocol.WebhookResultQueued:
		if d.Test {
			return locales.SchedulesDeliveryTestPassed(cx), ui.BadgeSuccess
		}
		return locales.SchedulesDeliveryStarted(cx), ui.BadgeSuccess
	case protocol.WebhookResultDuplicate:
		return locales.SchedulesDeliveryDuplicate(cx), ui.BadgeNeutral
	case protocol.WebhookResultFiltered:
		return locales.SchedulesDeliveryFiltered(cx), ui.BadgeNeutral
	case protocol.WebhookResultIgnored:
		return locales.SchedulesDeliveryPaused(cx), ui.BadgeNeutral
	case protocol.WebhookResultPing:
		return locales.SchedulesDeliveryPing(cx), ui.BadgeNeutral
	}
	text := locales.SchedulesDeliveryRefused(cx)
	if d.Count > 1 {
		text += " ×" + strconv.Itoa(d.Count)
	}
	return text, ui.BadgeDanger
}

// deliveriesRow lists what the endpoint received lately and what became of it, with a button that sends a test.
func (f *triggerForm) deliveriesRow(app *state.AppState) func(cx *core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		// The host announces the schedule after each delivery, which brings the list up to date while the dialog is open.
		cx.Effect(func() {
			app.Schedules.Get()
			if ep := f.endpoint.Get(); ep != nil {
				f.loadDeliveries(app, ep.ID)
			}
		})
		return motion.FormRow{
			TitleFunc: func() string { return locales.SchedulesDeliveries(cx) },
			DetailFunc: func() string {
				if len(f.deliveries.Get()) == 0 {
					return locales.SchedulesDeliveriesNone(cx)
				}
				return ""
			},
			Control: motion.Action{
				TestID:   "sched-webhook-test",
				TextFunc: func() string { return locales.SchedulesDeliveryTest(cx) },
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return !f.canTest() },
				OnPress:  func() { f.testDelivery(cx, app) },
			},
			Below: core.Show{
				When: func() bool { return len(f.deliveries.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "sched-webhook-deliveries",
						Style:  core.Style{Gap: 6},
						Children: []core.Node{
							// A counted refusal keeps its id, so its row reads the delivery reactively.
							core.Each(f.deliveries.Get, func(d protocol.WebhookDelivery) string { return strconv.FormatInt(d.ID, 10) }, func(cx *core.Scope, item func() protocol.WebhookDelivery, _ func() int) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string { return item().ReceivedAt.Local().Format("01-02 15:04:05") },
											Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5, FlexShrink: core.NoShrink},
											StyleFunc:   theme.Colored(colors.Muted),
										},
										core.Text{
											ContentFunc: func() string {
												if r := item().Reason; r != "" {
													return webhookRefusal(cx, r)
												}
												return item().Label()
											},
											MaxLines:  1,
											Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
											StyleFunc: theme.Colored(colors.Text),
										},
										motion.Badge{
											TextFunc:    func() string { text, _ := deliveryBadge(cx, item()); return text },
											VariantFunc: func() ui.BadgeVariant { _, v := deliveryBadge(cx, item()); return v },
										},
									},
								}
							}),
						},
					}
				},
			},
		}
	}
}
