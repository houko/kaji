package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ContextWindowSheet is how full the open session's context is and what it was filled with, how much of the account is left, and the way to make room.
func ContextWindowSheet(cx *core.Scope, app *state.AppState) core.Node {
	usage := func() protocol.SessionUsage { return formdata.SelectedUsage(app) }
	number := func(n int64) string { return i18n.FormatInteger(i18n.Language(cx), float64(n)) }
	return phone.Sheet{TestID: "context-window-dialog", Open: app.ContextWindowOpen.Get, OnClose: func() { app.ContextWindowOpen.Set(false) }, Title: func() string { return locales.PhWorkContext(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		fill := func() float64 {
			if u := usage(); u.ContextWindowMaxTokens > 0 {
				return float64(int(100 * float64(u.ContextWindowUsed) / float64(u.ContextWindowMaxTokens)))
			}
			return 0
		}
		return core.Group{
			usageMeter(cx, func() string {
				return number(int64(usage().ContextWindowUsed)) + " / " + number(int64(usage().ContextWindowMaxTokens))
			}, fill, func() string { return usageview.FormatPercent(fill()) }, nil),
			sheetFacts(cx,
				phone.OrderFact(cx, "", func() string { return locales.ContextInputTokens(cx) }, func() string { return number(int64(usage().InputTokens)) }),
				phone.OrderFact(cx, "", func() string { return locales.ContextCachedTokens(cx) }, func() string { return number(int64(usage().CachedInputTokens)) }),
				phone.OrderFact(cx, "", func() string { return locales.ContextOutputTokens(cx) }, func() string { return number(int64(usage().OutputTokens)) }),
				phone.OrderFact(cx, "", func() string { return locales.ContextEstCost(cx) }, func() string { return usageview.Spend(usage().TotalCostUSD) }),
			),
			accountUsage(cx, app),
			core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
				phone.Button{TestID: "btn-compact-context", Kind: phone.Primary, Text: func() string { return locales.ContextCompactNow(cx) }, Disabled: func() bool { return !phone.Online(app) || app.SelectedSession() == nil }, OnPress: func() { formdata.CompactContext(app) }},
			}},
		}
	})}}
}

// sheetFacts lists lines that only say something, with a hairline under each but the last.
func sheetFacts(cx *core.Scope, facts ...core.Node) core.Node {
	var kids []core.Node
	for _, f := range facts {
		kids = append(kids, f, phone.Hairline(cx, phone.Inset))
	}
	return core.View{Children: kids}
}

// usageMeter is how much of something is used, as value says it and a bar, with what note says about it below.
func usageMeter(cx *core.Scope, label func() string, pct func() float64, value, note func() string) core.Node {
	colors := phone.ColorsOf(cx)
	kids := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
			phone.Label(label, phone.TypeLabel.Merge(phone.Grow).Merge(core.Style{FontVariant: core.FontTabularNums}), colors.Text, 1),
			phone.Label(value, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}), colors.Text, 1),
		}},
		core.View{Style: core.Style{Height: core.Pt(6), CornerRadius: 3, Overflow: core.Hidden}, StyleFunc: theme.Filled(colors.Surface3), Children: []core.Node{
			core.View{Style: core.Style{Height: core.Pct(100), CornerRadius: 3}, StyleFunc: func() core.Style {
				bar := colors.Text()
				if pct() >= 85 {
					bar = colors.WaitingFill()
				}
				return core.Style{Width: core.Pct(float32(min(max(pct(), 0), 100))), Background: bar}
			}},
		}},
	}
	if note != nil {
		kids = append(kids, core.Show{When: func() bool { return note() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(note, phone.TypeMeta, colors.Faint, 2) }})
	}
	return core.View{Style: core.Style{Gap: 6, Padding: core.Symmetric(8, phone.Inset)}, Children: kids}
}

// accountUsage is what the open session's provider has left on the account, nothing while its source reports no quota.
func accountUsage(cx *core.Scope, app *state.AppState) core.Node {
	snap := func() protocol.UsageSnapshot {
		if ag := app.SelectedSession(); ag != nil {
			u, _ := app.UsageSnapshotFor(ag.Provider)
			return u
		}
		return protocol.UsageSnapshot{}
	}
	return core.Show{When: func() bool { u := snap(); return u.Status != "unavailable" && usageview.HasWindows(u) }, Then: func(cx *core.Scope) core.Node {
		now, colors := usageview.MinuteClock(cx), phone.ColorsOf(cx)
		return core.View{TestID: "context-account-usage", Children: []core.Node{
			phone.SectionHeader(cx, func() string { return snap().Label }, func() string { return usageview.PlanLabel(cx, snap().Plan) }),
			core.View{StyleFunc: func() core.Style { return usageview.KeptStyle(snap()) }, Children: []core.Node{core.Each(func() []protocol.UsageMetric {
				var out []protocol.UsageMetric
				for _, m := range snap().Metrics {
					if state.IsUsageWindow(m) {
						out = append(out, m)
					}
				}
				return out
			}, func(m protocol.UsageMetric) string { return m.ID }, func(cx *core.Scope, m func() protocol.UsageMetric, _ func() int) core.Node {
				return usageMeter(cx, func() string { return m().Label }, func() float64 { return usageview.Share(m(), now.Get()) }, func() string { return usageview.ShareText(cx, m(), now.Get()) }, func() string {
					pace := state.ComputeUsagePace(m(), snap().FetchedAt, now.Get())
					return strings.Trim(usageview.ResetLabel(cx, m().ResetAt, now.Get())+" · "+usageview.PaceLabel(cx, pace, now.Get()), " ·")
				})
			})}},
			core.Show{When: func() bool { return state.UsageKept(snap()) }, Then: func(*core.Scope) core.Node {
				return phone.Label(func() string { return usageview.FailureNote(cx, snap(), now.Get()) }, phone.TypeMeta.Merge(core.Style{Padding: core.Symmetric(0, phone.Inset)}), colors.Faint, 0)
			}},
		}}
	}}
}
