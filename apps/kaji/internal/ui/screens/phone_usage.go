package screens

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsUsageHigh is the share of a quota from which on its bar is in the color of what waits for the user.
const settingsUsageHigh = 80

// PhoneUsage is the page of what the sessions use: quotas, tokens and spend, and the memory and CPU of what runs.
func PhoneUsage(cx *core.Scope, app *state.AppState) core.Node {
	tab := app.Resources.UsageTab
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "usage-modal", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, func() string { return locales.NavUsage(cx) }, phone.Back(cx, app),
				phone.IconButton{TestID: "usage-refresh-btn", Icon: lucide.RefreshCw, Label: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { refreshUsage(app) }}),
			phone.Column("screen-usage", core.View{Style: core.Style{Padding: core.Edges{Top: 4, Bottom: 16}}, Children: []core.Node{
				core.View{TestID: "usage-tabs", Style: core.Style{Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Bottom: 12}}, Children: []core.Node{phone.Segments(cx, "usage-tab-", []string{state.UsageTabQuotas, state.UsageTabResources}, func(v string) string {
					if v == state.UsageTabResources {
						return locales.UsageTabResources(cx)
					}
					return locales.UsageTabQuotas(cx)
				}, func(v string) string { return v }, tab.Get, func(v string) { tab.Set(v) })}},
				core.Show{When: func() bool { return tab.Get() == state.UsageTabResources }, Then: func(cx *core.Scope) core.Node { return settingsResources(cx, app) }, Else: func(cx *core.Scope) core.Node { return settingsQuotas(cx, app) }},
			}}),
		}}
	})
}

// settingsResets is when a quota starts over: a time today, a weekday within the week, a date after it. It is empty while that is not known or past.
func settingsResets(cx *core.Scope, resetAt string, now time.Time) string {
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

// settingsMeter is a bar filled to pct of 100.
func settingsMeter(cx *core.Scope, pct func() float64) core.Node {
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

// settingsQuotas are the totals of everything recorded, then a card for each provider with its quota windows.
func settingsQuotas(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	total := func(label func() string, of func() string) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(88), Gap: 1}, Children: []core.Node{
			phone.Label(of, phone.TypeName.Merge(core.Style{FontVariant: core.FontTabularNums}), colors.Text, 1),
			phone.Label(label, phone.TypeMeta, colors.Faint, 2),
		}}
	}
	lang := func() string { return i18n.Language(cx) }
	app.KeepUsageFresh(cx, usageview.MinuteClock(cx))
	return core.Show{When: func() bool { return len(app.UsageSnapshots.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return phone.EmptyList(cx, lucide.Gauge, func() string { return locales.UsageNoSources(cx) }, phone.Button{TestID: "usage-refresh", Text: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { app.RefreshUsage(true) }})
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			core.View{TestID: "usage-totals", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12, Margin: core.Symmetric(0, phone.Inset), Padding: core.Symmetric(14, phone.Inset)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
				total(func() string { return locales.UsageTotalSessions(cx) }, func() string {
					n := 0
					for _, s := range app.UsageSnapshots.Get() {
						n += s.Sessions
					}
					return i18n.FormatInteger(lang(), float64(n))
				}),
				total(func() string { return locales.UsageTotalTokens(cx) }, func() string {
					var n int64
					for _, s := range app.UsageSnapshots.Get() {
						n += s.InputTokens + s.OutputToken
					}
					return i18n.FormatInteger(lang(), float64(n))
				}),
				total(func() string { return locales.UsageRecordedSpend(cx) }, func() string {
					var n float64
					for _, s := range app.UsageSnapshots.Get() {
						n += s.CostUSD
					}
					return fmt.Sprintf("$%.2f", n)
				}),
			}},
			core.Each(app.UsageSnapshots.Get, func(u protocol.UsageSnapshot) string { return u.Provider }, func(cx *core.Scope, item func() protocol.UsageSnapshot, _ func() int) core.Node {
				return settingsQuota(cx, app, item)
			}),
		}}
	}}
}

// settingsQuota is one provider: its plan or why it has no quota, its windows and what else it counts.
func settingsQuota(cx *core.Scope, app *state.AppState, item func() protocol.UsageSnapshot) core.Node {
	colors := phone.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	windows := func() []protocol.UsageMetric {
		var out []protocol.UsageMetric
		for _, m := range item().Metrics {
			if state.IsUsageWindow(m) {
				out = append(out, m)
			}
		}
		// A source without windows can still say how much of its quota is used.
		if u := item(); len(out) == 0 && u.UsedPercent > 0 {
			out = append(out, protocol.UsageMetric{Label: usageview.PlanLabel(cx, u.Plan), UsedPercent: u.UsedPercent, ResetAt: u.ResetAt})
		}
		return out
	}
	aside := func() string {
		switch u := item(); {
		case u.Error != "" || u.ErrorCode != "":
			return ""
		case u.CostUSD > 0:
			return fmt.Sprintf("$%.2f", u.CostUSD)
		case u.Plan != "":
			return usageview.PlanLabel(cx, u.Plan)
		case u.Status != "ok":
			return usageview.StatusLabel(cx, u.Status)
		}
		return ""
	}
	extra := func() string {
		var out []string
		for _, m := range usageChipMetrics(item()) {
			out = append(out, usageview.FormatMetricValue(m))
		}
		return strings.Join(out, "\n")
	}
	line := func(text func() string, tint func() core.Color) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(text, phone.TypeMeta.Merge(core.Style{Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset}}), tint, 0)
		}}
	}
	provider := item().Provider
	return core.View{TestID: "usage-card-" + provider, Style: core.Style{Margin: core.Symmetric(0, phone.Inset), Padding: core.Symmetric(12, 0)}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(28), Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
			theme.ProviderMark{Provider: provider, Extends: app.ProviderExtends(provider), Size: 21},
			phone.Label(func() string { return item().Label }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			phone.Label(aside, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.Shrink(1), MaxWidth: core.Pct(50)}), colors.Faint, 1),
		}},
		core.Each(windows, func(m protocol.UsageMetric) string { return m.ID }, func(cx *core.Scope, metric func() protocol.UsageMetric, _ func() int) core.Node {
			id := metric().ID
			pace := func() state.UsagePace { return state.ComputeUsagePace(metric(), item().FetchedAt, now.Get()) }
			pct := func() float64 { return usageview.Share(metric(), now.Get()) }
			// What the pace leads to, then when the quota starts over.
			note := func() string {
				var out []string
				for _, s := range []string{usageview.PaceLabel(cx, pace(), now.Get()), settingsResets(cx, metric().ResetAt, now.Get())} {
					if s != "" {
						out = append(out, s)
					}
				}
				return strings.Join(out, " · ")
			}
			pinned := func() bool { return app.IsUsagePinned(provider, id) }
			body := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
					phone.Label(func() string { return metric().Label }, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
					phone.Label(func() string { return usageview.ShareText(cx, metric(), now.Get()) }, phone.TypeBody.Merge(core.Style{FontWeight: ui.Semibold, FontVariant: core.FontTabularNums}), colors.Text, 1),
				}},
				core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{settingsMeter(cx, pct)}},
				core.Show{When: func() bool { return note() != "" }, Then: func(*core.Scope) core.Node {
					return phone.Label(note, phone.TypeMeta, func() core.Color {
						if usageview.Tone(metric(), item().FetchedAt, now.Get()) == state.UsageToneDanger {
							return colors.Danger()
						}
						return colors.Faint()
					}, 2)
				}},
			}
			style := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 4}
			testID := "usage-window-" + provider + "-" + id
			kept := func() core.Style { return usageview.KeptStyle(item()) }
			if id == "" {
				return core.View{TestID: testID, Style: core.Style{Gap: 4, Padding: core.Symmetric(8, phone.Inset)}, StyleFunc: kept, Children: body}
			}
			// The mark chooses which windows the card on the settings page reads.
			name := func() string { return item().Label + " " + metric().Label }
			return core.View{TestID: testID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Edges{Top: 8, Left: phone.Inset, Right: 4, Bottom: 8}}, Children: []core.Node{
				core.View{Style: style, StyleFunc: kept, Children: body},
				phone.IconButton{TestID: "usage-pin-" + provider + "-" + id, Icon: lucide.Pin, Size: 18, Tint: func() core.Color {
					if pinned() {
						return colors.AccentText()
					}
					return colors.Border()
				}, Label: func() string {
					if pinned() {
						return locales.PhSettingsUnpin(cx, name())
					}
					return locales.PhSettingsPin(cx, name())
				}, OnPress: func() { app.ToggleUsagePin(provider, id) }},
			}}
		}),
		line(extra, colors.Muted),
		line(func() string { return usageview.FailureNote(cx, item(), now.Get()) }, colors.Faint),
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
		settingsPress(cx, "more-usage", label, core.Style{Padding: core.Symmetric(13, phone.Inset), Gap: 4}, func() { app.UsageOpen.Set(true) },
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(24)}, Children: []core.Node{
				phone.Label(func() string { return locales.NavUsage(cx) }, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
				phone.Push(cx),
			}},
			core.Each(tops.Get, func(t state.PinnedUsageWindow) string { return t.Provider }, func(cx *core.Scope, item func() state.PinnedUsageWindow, _ func() int) core.Node {
				pct := func() float64 { return usageview.Share(item().Metric, now.Get()) }
				resets := func() string { return settingsResets(cx, item().Metric.ResetAt, now.Get()) }
				return core.View{TestID: "settings-usage-" + item().Provider, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(28)}, StyleFunc: func() core.Style { return usageview.KeptStyle(item().Snapshot) }, Children: []core.Node{
					phone.Label(func() string { return item().ProviderLabel }, phone.TypeBody.Merge(core.Style{Width: core.Pct(20), MinWidth: core.Pt(58)}), colors.Text, 1),
					settingsMeter(cx, pct),
					phone.Label(func() string { return usageview.ShareText(cx, item().Metric, now.Get()) }, phone.TypeScope.Merge(core.Style{FontWeight: ui.Semibold, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink, MinWidth: core.Pt(34)}), colors.Text, 1),
					core.Show{When: func() bool { return resets() != "" }, Then: func(*core.Scope) core.Node {
						return phone.Label(resets, phone.TypeScope.Merge(core.Style{FlexShrink: core.NoShrink, MinWidth: core.Pt(72), TextAlign: core.TextAlignRight}), colors.Faint, 1)
					}},
				}}
			}),
		),
	}}
}

// settingsResources is what runs on the computer, by project, with the memory and CPU of each and the action that ends it.
func settingsResources(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	res := app.Resources
	// Load on open and again when the active host changes.
	cx.Effect(func() {
		_ = app.ServerInfo.Get()
		cx.Untrack(res.RefreshSnapshot)
	})
	groups := func() []state.ResourceGroup {
		snap := res.Snapshot.Get()
		if snap == nil {
			return nil
		}
		return state.GroupResourceUsage(snap.Usage, app.Workspaces.Get(), app.Projects.Get(), res.Sort.Get())
	}
	return core.View{TestID: "usage-resources", Children: []core.Node{
		core.Show{When: func() bool { return res.Snapshot.Get() != nil }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string {
				if snap := res.Snapshot.Get(); snap != nil {
					return usageview.MachineSummary(cx, snap.Machine)
				}
				return ""
			}, phone.TypeBody.Merge(core.Style{Padding: core.Edges{Left: 2 * phone.Inset, Right: 2 * phone.Inset, Bottom: 10}}), colors.Muted, 0)
		}},
		core.View{Style: core.Style{Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{phone.Segments(cx, "usage-resources-sort-", []string{state.ResourceSortMemory, state.ResourceSortCPU, state.ResourceSortName}, func(v string) string {
			switch v {
			case state.ResourceSortCPU:
				return locales.ResourcesSortCPU(cx)
			case state.ResourceSortName:
				return locales.ResourcesSortName(cx)
			}
			return locales.ResourcesSortMemory(cx)
		}, func(v string) string { return v }, res.Sort.Get, func(v string) { res.Sort.Set(v) })}},
		core.Show{When: func() bool { return res.SnapshotErr.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "usage-resources-error", Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{phone.Label(res.SnapshotErr.Get, phone.TypeBody, colors.Danger, 0)}}
		}},
		core.Show{When: func() bool { return res.Snapshot.Get() != nil && len(res.Snapshot.Get().Usage) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "usage-resources-empty", Children: []core.Node{phone.EmptyList(cx, lucide.Cpu, func() string { return locales.ResourcesEmpty(cx) })}}
		}},
		core.Each(groups, func(g state.ResourceGroup) string { return "group-" + g.Key }, func(cx *core.Scope, group func() state.ResourceGroup, _ func() int) core.Node {
			title := func() string {
				switch g := group(); {
				case g.Key == "":
					return locales.ResourcesOther(cx)
				case g.Project != "" && g.Project != g.Title:
					return g.Project + " · " + g.Title
				default:
					return g.Title
				}
			}
			return core.View{TestID: "usage-resources-group-" + group().Key, Children: []core.Node{
				phone.CardTitle(cx, title),
				phone.Card(cx, "", core.Each(func() []protocol.ResourceUsage { return group().Usage }, func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.ID }, func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
					icon := func() *core.SVG {
						switch item().Kind {
						case protocol.ResourceKindTerminal:
							return lucide.SquareTerminal()
						case protocol.ResourceKindScript:
							return lucide.Play()
						}
						return lucide.Bot()
					}
					return core.View{TestID: "usage-resource-row-" + item().ID, Children: []core.Node{settingsLine{Icon: icon, Title: func() string { return item().Name }, Detail: func() string {
						return state.FormatBytes(item().MemoryBytes) + " · CPU " + usageview.FormatPercent(math.Round(item().CPUPercent)) + " · " + locales.ResourcesProcesses(cx, item().Processes)
					}, End: phone.TextAction(cx, "usage-resource-end-"+item().ID, func() string { return locales.ResourcesEnd(cx) }, func() { app.Resources.ConfirmEnd(item()) })}}}
				})),
			}}
		}),
	}}
}
