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
	Start   time.Time
	dateKey string
	protocol.UsageTotal
	// Share is the day's part of the highest day.
	Share float32
}

// appendDateOnly appends YYYY-MM-DD without time.Format layout parsing.
func appendDateOnly(b []byte, t time.Time) []byte {
	y, m, d := t.Date()
	if y >= 0 && y < 10000 {
		b = append(b,
			byte('0'+(y/1000)%10),
			byte('0'+(y/100)%10),
			byte('0'+(y/10)%10),
			byte('0'+y%10),
		)
	} else {
		b = strconv.AppendInt(b, int64(y), 10)
	}
	return append(b, '-',
		byte('0'+int(m)/10), byte('0'+int(m)%10),
		'-',
		byte('0'+d/10), byte('0'+d%10),
	)
}

func addHistoryRow(t *protocol.UsageTotal, r *protocol.UsageHistoryRow) {
	t.Turns += r.Turns
	t.InputTokens += r.InputTokens
	t.CachedInputTokens += r.CachedInputTokens
	t.OutputTokens += r.OutputTokens
	t.CostUSD += r.CostUSD
}

// historyBars sums the view's rows per day, days without a turn included.
func historyBars(v *state.UsageHistoryView) []historyBar {
	if v == nil {
		return nil
	}
	n := len(v.Starts)
	bars := make([]historyBar, n)
	if n == 0 {
		return bars
	}

	var stackUnix [96]int64
	var startsUnix []int64
	if n <= len(stackUnix) {
		startsUnix = stackUnix[:n]
	} else {
		startsUnix = make([]int64, n)
	}
	// Pack all YYYY-MM-DD date keys into one string backing allocation instead of n separate strings.
	var stackDates [96 * 10]byte
	var dateBuf []byte
	if n <= 96 {
		dateBuf = stackDates[:0]
	} else {
		dateBuf = make([]byte, 0, n*10)
	}
	var stackOffsets [96 + 1]int
	var dateOff []int
	if n <= 96 {
		dateOff = stackOffsets[:n+1]
	} else {
		dateOff = make([]int, n+1)
	}
	sorted := true
	for i, at := range v.Starts {
		u := at.Unix()
		startsUnix[i] = u
		bars[i].Start = at
		dateOff[i] = len(dateBuf)
		dateBuf = appendDateOnly(dateBuf, at)
		if i > 0 && u <= startsUnix[i-1] {
			sorted = false
		}
	}
	dateOff[n] = len(dateBuf)
	allDates := string(dateBuf)
	for i := range bars {
		bars[i].dateKey = allDates[dateOff[i]:dateOff[i+1]]
	}

	rows := v.History.Rows
	var top int64
	if sorted {
		firstUnix, lastDayUnix := startsUnix[0], startsUnix[n-1]
		lastUnix := int64(0)
		lastIdx := -1
		for ri := range rows {
			r := &rows[ri]
			u := r.Start.Unix()
			if u < firstUnix || u > lastDayUnix {
				continue
			}
			idx := -1
			if lastIdx >= 0 {
				if u == lastUnix {
					idx = lastIdx
				} else if lastIdx+1 < n && startsUnix[lastIdx+1] == u {
					idx = lastIdx + 1
				} else if lastIdx > 0 && startsUnix[lastIdx-1] == u {
					idx = lastIdx - 1
				}
			}
			if idx < 0 {
				// Direct day-offset estimate handles 24h days in O(1) and DST 23h/25h days in ±1 check.
				est := int((u - firstUnix) / 86400)
				if est >= 0 && est < n && startsUnix[est] == u {
					idx = est
				} else if est+1 >= 0 && est+1 < n && startsUnix[est+1] == u {
					idx = est + 1
				} else if est-1 >= 0 && est-1 < n && startsUnix[est-1] == u {
					idx = est - 1
				} else {
					lo, hi := 0, n
					for lo < hi {
						mid := int(uint(lo+hi) >> 1)
						if startsUnix[mid] < u {
							lo = mid + 1
						} else {
							hi = mid
						}
					}
					if lo < n && startsUnix[lo] == u {
						idx = lo
					}
				}
			}
			if idx >= 0 {
				lastUnix, lastIdx = u, idx
				addHistoryRow(&bars[idx].UsageTotal, r)
				if tok := bars[idx].InputTokens + bars[idx].OutputTokens; tok > top {
					top = tok
				}
			}
		}
	} else {
		index := make(map[int64]int, n)
		for i, u := range startsUnix {
			index[u] = i
		}
		for ri := range rows {
			r := &rows[ri]
			if i, ok := index[r.Start.Unix()]; ok {
				addHistoryRow(&bars[i].UsageTotal, r)
				if tok := bars[i].InputTokens + bars[i].OutputTokens; tok > top {
					top = tok
				}
			}
		}
	}
	invTop := float32(1) / float32(max(top, 1))
	for i := range bars {
		bars[i].Share = float32(bars[i].InputTokens+bars[i].OutputTokens) * invTop
	}
	return bars
}

func historyChart(cx *core.Scope, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	bars := core.NewMemoFunc(cx, func() []historyBar { return historyBars(h.View.Get()) }, nil)
	top := func() string {
		var n int64
		for _, b := range bars.Get() {
			if tok := b.Tokens(); tok > n {
				n = tok
			}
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
				core.Each(bars.Get, func(b historyBar) string { return b.dateKey }, func(cx *core.Scope, bar func() historyBar, _ func() int) core.Node {
					id := bar().dateKey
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
	var out strings.Builder
	out.Grow(48)
	out.WriteString(historyDay(cx, b.Start))
	out.WriteString(" · ")
	out.WriteString(CompactTokens(b.Tokens()))
	out.WriteByte(' ')
	out.WriteString(locales.UsageHistoryTokens(cx))
	if b.CostUSD > 0 {
		out.WriteString(" · ")
		out.WriteString(Spend(b.CostUSD))
	}
	return out.String()
}

type historyModelPair struct {
	provider string
	model    string
}

// historyTotals aggregates v's rows by model or project and sorts them by descending tokens then cost.
// Model grouping uses a struct key and packs all output keys into a single string allocation.
func historyTotals(v *state.UsageHistoryView, by string) []protocol.UsageTotal {
	if v == nil {
		return nil
	}
	rows := v.History.Rows
	if len(rows) == 0 {
		return []protocol.UsageTotal{}
	}
	var totals []protocol.UsageTotal
	if by == state.UsageByProject {
		totals = make([]protocol.UsageTotal, 0, min(len(rows), 8))
		var index map[string]int
		for ri := range rows {
			r := &rows[ri]
			k := cmp.Or(r.Project, r.ProjectID)
			idx := -1
			if index == nil {
				for j := range totals {
					if totals[j].Key == k {
						idx = j
						break
					}
				}
				if idx < 0 {
					if len(totals) >= 8 {
						index = make(map[string]int, 16)
						for j := range totals {
							index[totals[j].Key] = j
						}
						idx = len(totals)
						index[k] = idx
						totals = append(totals, protocol.UsageTotal{Key: k})
					} else {
						idx = len(totals)
						totals = append(totals, protocol.UsageTotal{Key: k})
					}
				}
			} else {
				var ok bool
				idx, ok = index[k]
				if !ok {
					idx = len(totals)
					index[k] = idx
					totals = append(totals, protocol.UsageTotal{Key: k})
				}
			}
			addHistoryRow(&totals[idx], r)
		}
	} else {
		capHint := min(len(rows), 24)
		totals = make([]protocol.UsageTotal, 0, capHint)
		index := make(map[historyModelPair]int, capHint)
		var pairBuf [32]historyModelPair
		pairs := pairBuf[:0]
		keyBytes := 0
		for ri := range rows {
			r := &rows[ri]
			pair := historyModelPair{provider: r.Provider, model: r.Model}
			idx, ok := index[pair]
			if !ok {
				idx = len(totals)
				index[pair] = idx
				totals = append(totals, protocol.UsageTotal{})
				pairs = append(pairs, pair)
				keyBytes += len(pair.provider) + 1 + len(pair.model)
			}
			addHistoryRow(&totals[idx], r)
		}
		var kb strings.Builder
		kb.Grow(keyBytes)
		var offBuf [33]int
		offs := offBuf[:0]
		if len(pairs)+1 > len(offBuf) {
			offs = make([]int, 0, len(pairs)+1)
		}
		for i := range pairs {
			offs = append(offs, kb.Len())
			kb.WriteString(pairs[i].provider)
			kb.WriteByte(0)
			kb.WriteString(pairs[i].model)
		}
		offs = append(offs, kb.Len())
		allKeys := kb.String()
		for i := range totals {
			totals[i].Key = allKeys[offs[i]:offs[i+1]]
		}
	}
	protocol.SortUsageTotals(totals)
	return totals
}

func historyTable(cx *core.Scope, app *state.AppState, h *state.UsageHistoryState) core.Node {
	colors := ui.ColorsOf(cx)
	rows := core.NewMemoFunc(cx, func() []protocol.UsageTotal {
		return historyTotals(h.View.Get(), h.By.Get())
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
	var buf [32]byte
	buf[0] = '$'
	b := strconv.AppendFloat(buf[:1], usd, 'f', 2, 64)
	return string(b)
}

// CompactTokens writes a token count in three digits or so: 940, 12.4k, 3.1M.
func CompactTokens(n int64) string {
	var (
		v      float64
		suffix byte
	)
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 999_500:
		v, suffix = float64(n)/1e3, 'k'
	case n < 999_500_000:
		v, suffix = float64(n)/1e6, 'M'
	default:
		v, suffix = float64(n)/1e9, 'B'
	}
	prec := 1
	if v >= 99.95 {
		prec = 0
	}
	var buf [24]byte
	b := strconv.AppendFloat(buf[:0], v, 'f', prec, 64)
	b = append(b, suffix)
	return string(b)
}
