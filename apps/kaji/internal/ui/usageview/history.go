package usageview

import (
	"cmp"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	historyChartHeight = 132
	historyColumnWidth = 76
)

// historyPeriods are the lengths of the period to choose from, in days.
var historyPeriods = []int{7, 30, 90}

// History is the History tab: what the turns of the chosen days used, by day and by model or project.
func History(cx *core.Scope, app *state.AppState) core.Node {
	h, colors := app.Resources.History, ui.ColorsOf(cx)
	// Reading again when the host changes, and on opening the tab.
	cx.Effect(func() {
		if app.Client() != nil {
			cx.Untrack(h.Refresh)
		}
	})
	total := core.NewMemo(cx, func() protocol.UsageTotal {
		var t protocol.UsageTotal
		if v := h.View.Get(); v != nil {
			for _, r := range v.History.Rows {
				t.Add(r)
			}
		}
		return t
	})
	return core.View{
		TestID: "usage-history",
		Style:  core.Style{Gap: 16},
		Children: []core.Node{
			motion.Tabs[int]{
				TestID: "usage-history-days",
				Size:   ui.SizeSmall,
				OptionsFunc: func() []ui.Option[int] {
					opts := make([]ui.Option[int], len(historyPeriods))
					for i, n := range historyPeriods {
						opts[i] = ui.Option[int]{Value: n, Label: locales.UsageHistoryDays(cx, n), TestID: "usage-history-days-" + strconv.Itoa(n)}
					}
					return opts
				},
				Value:    h.Days.Get,
				OnChange: h.SetDays,
			},
			core.Show{When: func() bool { return historyNote(cx, h) != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "usage-history-note", Children: []core.Node{theme.Textf(func() string { return historyNote(cx, h) }, 12.5, ui.Regular, colors.Muted)}}
			}},
			core.Show{When: func() bool { return total.Get().Turns > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 20}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 28}, Children: []core.Node{
						historyFigure("tokens", colors, func() string { return locales.UsageHistoryTokens(cx) }, func() string { return CompactTokens(total.Get().Tokens()) }),
						historyFigure("cached", colors, func() string { return locales.UsageHistoryCached(cx) }, func() string { return CompactTokens(total.Get().CachedInputTokens) }),
						historyFigure("spend", colors, func() string { return locales.UsageHistorySpend(cx) }, func() string { return Spend(total.Get().CostUSD) }),
						historyFigure("turns", colors, func() string { return locales.UsageHistoryTurns(cx) }, func() string { return i18n.FormatInteger(i18n.Language(cx), float64(total.Get().Turns)) }),
					}},
					historyChart(cx, h),
					historyTable(cx, app, h),
				}}
			}},
		},
	}
}

// historyNote says why the tab shows no figures, or that they do not reach back over the whole period.
func historyNote(cx *core.Scope, h *state.UsageHistoryState) string {
	if h.NeedsUpdate.Get() {
		return locales.UsageHistoryNeedsUpdate(cx)
	}
	if err := h.Err.Get(); err != "" {
		return err
	}
	v := h.View.Get()
	switch {
	case v == nil:
		return ""
	case len(v.History.Rows) == 0:
		return locales.UsageHistoryEmpty(cx)
	case v.History.Since != nil && v.History.Since.After(v.Starts[0]):
		return locales.UsageHistorySince(cx, historyDay(cx, v.History.Since.Local()))
	}
	return ""
}

func historyFigure(id string, colors ui.Colors, label, value func() string) core.Node {
	return core.View{TestID: "usage-history-" + id, Style: core.Style{Gap: 2}, Children: []core.Node{
		theme.Textf(label, 11.5, ui.Regular, colors.Muted),
		theme.Textf(value, 20, ui.Semibold, colors.Text),
	}}
}

// historyBar is one day of the chart.
type historyBar struct {
	Start time.Time
	protocol.UsageTotal
	// Share is the day's part of the highest day.
	Share float32
}

// historyBars sums the view's rows per day, days without a turn included.
func historyBars(v *state.UsageHistoryView) []historyBar {
	if v == nil {
		return nil
	}
	bars := make([]historyBar, len(v.Starts))
	index := make(map[int64]int, len(bars))
	for i, at := range v.Starts {
		bars[i].Start = at
		index[at.Unix()] = i
	}
	var top int64
	for _, r := range v.History.Rows {
		if i, ok := index[r.Start.Unix()]; ok {
			bars[i].Add(r)
			top = max(top, bars[i].Tokens())
		}
	}
	for i := range bars {
		bars[i].Share = float32(bars[i].Tokens()) / float32(max(top, 1))
	}
	return bars
}

func historyChart(cx *core.Scope, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	bars := core.NewMemoFunc(cx, func() []historyBar { return historyBars(h.View.Get()) }, nil)
	top := func() string {
		var n int64
		for _, b := range bars.Get() {
			n = max(n, b.Tokens())
		}
		return CompactTokens(n)
	}
	edge := func(last bool) func() string {
		return func() string {
			b := bars.Get()
			if len(b) == 0 {
				return ""
			}
			if last {
				return historyDay(cx, b[len(b)-1].Start)
			}
			return historyDay(cx, b[0].Start)
		}
	}
	return core.View{TestID: "usage-history-chart", Style: core.Style{Gap: 6}, Children: []core.Node{
		theme.Textf(top, 11, ui.Regular, colors.Muted),
		core.View{
			Style: core.Style{Direction: core.Row, Height: core.Pt(historyChartHeight), Borders: core.Edges{Top: 1, Bottom: 1}},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Top: colors.Line(), Bottom: colors.Border()}}
			},
			Children: []core.Node{
				core.Each(bars.Get, func(b historyBar) string { return b.Start.Format(time.DateOnly) }, func(cx *core.Scope, bar func() historyBar, _ func() int) core.Node {
					id := bar().Start.Format(time.DateOnly)
					say := func() string { return historyBarText(cx, bar()) }
					return ui.Tooltip{TestID: "usage-history-tip-" + id, TextFunc: say, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Trigger: core.View{
						TestID: "usage-history-day-" + id, Role: core.RoleImage, LabelFunc: say,
						Style:     core.Style{Height: core.Pct(100), JustifyContent: core.JustifyEnd, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 1)},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Inset()}} },
						Children: []core.Node{core.View{
							Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(28)},
							StyleFunc: func() core.Style {
								b := bar()
								height := b.Share * (historyChartHeight - 10)
								if b.Turns > 0 {
									height = max(height, 2)
								}
								radius := min(core.Points(height), 3)
								return core.Style{Height: core.Pt(core.Points(height)), Background: colors.Accent(), CornerRadii: core.Corners{TopLeft: radius, TopRight: radius}}
							},
						}},
					}}
				}),
			},
		},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
			theme.Textf(edge(false), 11, ui.Regular, colors.Muted),
			theme.Textf(edge(true), 11, ui.Regular, colors.Muted),
		}},
	}}
}

// historyBarText is what a day's bar says to the pointer and to a screen reader.
func historyBarText(cx *core.Scope, b historyBar) string {
	parts := []string{historyDay(cx, b.Start), CompactTokens(b.Tokens()) + " " + locales.UsageHistoryTokens(cx)}
	if b.CostUSD > 0 {
		parts = append(parts, Spend(b.CostUSD))
	}
	return strings.Join(parts, " · ")
}

func historyTable(cx *core.Scope, app *state.AppState, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	rows := core.NewMemoFunc(cx, func() []protocol.UsageTotal {
		v := h.View.Get()
		if v == nil {
			return nil
		}
		key := historyModelKey
		if h.By.Get() == state.UsageByProject {
			key = historyProjectKey
		}
		totals := v.History.Totals(key)
		protocol.SortUsageTotals(totals)
		return totals
	}, nil)
	number := func(value func() string, color func() core.Color) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(historyColumnWidth), AlignItems: core.AlignEnd, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Textf(value, 12.5, ui.Regular, color)}}
	}
	return core.View{TestID: "usage-history-table", Style: core.Style{Gap: 2}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Bottom: 6}}, Children: []core.Node{
			motion.Tabs[string]{
				TestID: "usage-history-by",
				Size:   ui.SizeSmall,
				OptionsFunc: func() []ui.Option[string] {
					return []ui.Option[string]{
						{Value: state.UsageByModel, Label: locales.UsageHistoryModels(cx), TestID: "usage-history-by-model"},
						{Value: state.UsageByProject, Label: locales.UsageHistoryProjects(cx), TestID: "usage-history-by-project"},
					}
				},
				Value:    h.By.Get,
				OnChange: h.By.Set,
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			number(func() string { return locales.UsageHistoryTokens(cx) }, colors.Muted),
			number(func() string { return locales.UsageHistoryOutput(cx) }, colors.Muted),
			number(func() string { return locales.UsageHistorySpend(cx) }, colors.Muted),
			number(func() string { return locales.UsageHistoryTurns(cx) }, colors.Muted),
		}},
		core.Each(rows.Get, func(t protocol.UsageTotal) string { return t.Key }, func(cx *core.Scope, row func() protocol.UsageTotal, _ func() int) core.Node {
			first, second, model := strings.Cut(row().Key, "\x00")
			name := func() string { return cmp.Or(first, locales.UsageHistoryNoProject(cx)) }
			mark := core.Node(nil)
			if model {
				name = func() string { return cmp.Or(second, locales.UsageHistoryDefaultModel(cx)) }
				mark = theme.ProviderMark{Provider: first, Extends: app.ProviderExtends(first), Size: 14}
			}
			return core.View{
				TestID:    "usage-history-row",
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(32), Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
						mark,
						core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
					}},
					number(func() string { return CompactTokens(row().Tokens()) }, colors.Text),
					number(func() string { return CompactTokens(row().OutputTokens) }, colors.Text),
					number(func() string { return Spend(row().CostUSD) }, colors.Text),
					number(func() string { return i18n.FormatInteger(i18n.Language(cx), float64(row().Turns)) }, colors.Text),
				},
			}
		}),
	}}
}

// historyModelKey and historyProjectKey name the rows of the table; only a model's key holds the separator, after its provider.
func historyModelKey(r protocol.UsageHistoryRow) string   { return r.Provider + "\x00" + r.Model }
func historyProjectKey(r protocol.UsageHistoryRow) string { return cmp.Or(r.Project, r.ProjectID) }

func historyDay(cx *core.Scope, at time.Time) string {
	return i18n.FormatDate(i18n.Language(cx), at, i18n.DateOptions{Skeleton: "MMMd"})
}

// Spend writes a cost in cents, and a dash for agents that report none.
func Spend(usd float64) string {
	if usd == 0 {
		return "–"
	}
	if usd < .005 {
		return "<$0.01"
	}
	return "$" + strconv.FormatFloat(usd, 'f', 2, 64)
}

// CompactTokens writes a token count in three digits or so: 940, 12.4k, 3.1M.
func CompactTokens(n int64) string {
	for _, u := range []struct {
		size float64
		name string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "k"}} {
		// Half a step below the unit rounds up to it.
		if v := float64(n) / u.size; v >= .9995 {
			if v >= 99.95 {
				return strconv.FormatFloat(v, 'f', 0, 64) + u.name
			}
			return strconv.FormatFloat(v, 'f', 1, 64) + u.name
		}
	}
	return strconv.FormatInt(n, 10)
}
