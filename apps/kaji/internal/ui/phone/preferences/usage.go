package preferences

import (
	"cmp"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsUsageHigh is the share of a quota from which on its bar is in the color of what waits for the user.
const settingsUsageHigh = 80

// SettingsResets is when a quota starts over: a time today, a weekday within the week, a date after it. It is empty while that is not known or past.
func SettingsResets(cx *core.Scope, resetAt string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, resetAt)
	if err != nil || !at.After(now) {
		return ""
	}
	at = at.In(now.Location())
	skeleton := "MMMd"
	switch days := at.Sub(now); {
	case at.YearDay() == now.YearDay() && days < 24*time.Hour:
		skeleton = "jm"
	case days < 6*24*time.Hour:
		skeleton = "E"
	}
	return locales.PhSettingsResets(cx, i18n.FormatDate(i18n.WithHourCycle(cx, i18n.Language(cx)), at, i18n.DateOptions{Skeleton: skeleton}))
}

// SettingsMeter is a bar filled to pct of 100.
func SettingsMeter(cx *core.Scope, pct func() float64) core.Node {
	colors := phone.ColorsOf(cx)
	return core.View{Style: core.Style{Height: core.Pt(6), FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(24), CornerRadius: 3, Overflow: core.Hidden}, StyleFunc: theme.Filled(colors.Surface3), Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pct(100), CornerRadius: 3}, StyleFunc: func() core.Style {
			fill := colors.Text()
			if pct() > settingsUsageHigh {
				fill = colors.WaitingFill()
			}
			return core.Style{Width: core.Pct(float32(math.Max(0, math.Min(100, pct())))), Background: fill}
		}},
	}}
}

// settingsUsageTops is what the settings page shows of each provider: of its chosen windows the one that is used up furthest.
func settingsUsageTops(app *state.AppState, now time.Time) []state.PinnedUsageWindow {
	var out []state.PinnedUsageWindow
	for _, w := range app.PinnedUsage() {
		w.ProviderLabel = cmp.Or(w.ProviderLabel, w.Provider)
		if n := len(out); n > 0 && out[n-1].Provider == w.Provider {
			if usageview.Share(w.Metric, now) > usageview.Share(out[n-1].Metric, now) {
				out[n-1] = w
			}
			continue
		}
		out = append(out, w)
	}
	return out
}

// settingsUsageCard sums the quotas up on the settings page and opens the page about them.
func settingsUsageCard(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	cx.Effect(func() {
		if phone.Online(app) {
			cx.Untrack(func() { app.RefreshUsage(false) })
		}
	})
	app.KeepUsageFresh(cx, now)
	tops := core.NewMemoFunc(cx, func() []state.PinnedUsageWindow { return settingsUsageTops(app, now.Get()) }, nil)
	label := func() string {
		parts := []string{locales.NavUsage(cx)}
		for _, t := range tops.Get() {
			parts = append(parts, t.ProviderLabel+" "+usageview.ShareText(cx, t.Metric, now.Get()))
		}
		return strings.Join(parts, ", ")
	}
	return core.View{Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		SettingsPress(cx, "more-usage", label, core.Style{Padding: core.Symmetric(13, phone.Inset), Gap: 4}, func() { app.UsageOpen.Set(true) },
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(24)}, Children: []core.Node{
				phone.Label(func() string { return locales.NavUsage(cx) }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
				phone.Push(cx),
			}},
			core.Each(tops.Get, func(t state.PinnedUsageWindow) string { return t.Provider }, func(cx *core.Scope, item func() state.PinnedUsageWindow, _ func() int) core.Node {
				pct := func() float64 { return usageview.Share(item().Metric, now.Get()) }
				resets := func() string { return SettingsResets(cx, item().Metric.ResetAt, now.Get()) }
				return core.View{TestID: "settings-usage-" + item().Provider, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(28)}, StyleFunc: func() core.Style { return usageview.KeptStyle(item().Snapshot) }, Children: []core.Node{
					phone.Label(func() string { return item().ProviderLabel }, phone.TypeBody.Merge(core.Style{Width: core.Pct(20), MinWidth: core.Pt(58)}), colors.Text, 1),
					SettingsMeter(cx, pct),
					phone.Label(func() string { return usageview.ShareText(cx, item().Metric, now.Get()) }, phone.TypeScope.Merge(core.Style{FontWeight: ui.Semibold, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink, MinWidth: core.Pt(34)}), colors.Text, 1),
					core.Show{When: func() bool { return resets() != "" }, Then: func(*core.Scope) core.Node {
						return phone.Label(resets, phone.TypeScope.Merge(core.Style{FlexShrink: core.NoShrink, MinWidth: core.Pt(72), TextAlign: core.TextAlignRight}), colors.Faint, 1)
					}},
				}}
			}),
		),
	}}
}
