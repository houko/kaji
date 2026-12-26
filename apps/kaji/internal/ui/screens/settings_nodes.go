package screens

import (
	"cmp"
	"math"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsNodes shows every daemon the app knows as a live card.
func settingsNodes(cx *core.Scope, app *state.AppState) core.Node {
	app.Nodes.Watch(cx, func() bool { return true })
	cx.Cleanup(app.Nodes.Dismiss)
	colors := ui.ColorsOf(cx)
	compact := motion.Look.Use(cx) != nil
	side, heading := core.Points(12), core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Medium}
	if compact {
		side, heading = phone.Inset, phone.TypeSection
	}
	summary := func() string {
		nodes, active := app.Nodes.List(), 0
		for _, n := range nodes {
			if n.Phase == state.NodeActive {
				active++
			}
		}
		return locales.NodesActive(cx, strconv.Itoa(active), strconv.Itoa(len(nodes)))
	}
	return core.Show{When: func() bool { return len(app.Nodes.List()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "settings-nodes", Style: core.Style{Gap: 7}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Gap: 12, Padding: core.Symmetric(0, side)}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.NodesTitle(cx) }, Style: heading, StyleFunc: theme.Colored(colors.Muted)},
				core.Text{TestID: "settings-nodes-summary", ContentFunc: summary, MaxLines: 1, Style: core.Style{FontSize: heading.FontSize, LineHeight: heading.LineHeight, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Muted)},
			}},
			core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				core.Each(app.Nodes.List, func(n state.Node) string { return n.ID }, func(cx *core.Scope, item func() state.Node, _ func() int) core.Node {
					return nodeCard(cx, app, item, compact)
				}),
			}},
			nodeConfirmDialog(cx, app, false), nodeConfirmDialog(cx, app, true),
		}}
	}}
}

// nodeCard is one daemon: its name and state, the live charts of its machine, and what it runs. A daemon out of reach is only its first lines.
func nodeCard(cx *core.Scope, app *state.AppState, item func() state.Node, compact bool) core.Node {
	colors := ui.ColorsOf(cx)
	id := "settings-node-" + core.Untracked(cx, item).ID
	style := core.Style{Gap: 12, Padding: core.All(14), CornerRadius: 12, BorderWidth: 1}
	if compact {
		style.CornerRadius, style.BorderWidth = phone.RadiusCard, 0
	}
	phase := func() core.Color { return hostview.PhaseColor(cx, item().Phase) }
	return core.View{TestID: id, Style: style, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
	}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(phase)},
				core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
				core.Text{TestID: id + "-state", ContentFunc: func() string { return hostview.PhaseWords(cx, item().Phase) }, MaxLines: 1, Style: core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Medium, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(phase)},
			}},
			core.Show{When: func() bool { return hostview.About(cx, item()) != "" }, Then: func(cx *core.Scope) core.Node {
				return nodeText(func() string { return hostview.About(cx, item()) }, colors.Muted, 1, 16)
			}},
			core.Show{When: func() bool { return item().Error != "" }, Then: func(cx *core.Scope) core.Node {
				return nodeText(func() string { return item().Error }, func() core.Color { return theme.StatusDanger(cx.Dark()) }, 3, 16)
			}},
		}},
		core.Show{When: func() bool { return item().Machine != nil }, Then: func(cx *core.Scope) core.Node {
			gap := core.Points(24)
			if compact {
				gap = 12
			}
			var metrics []core.Node
			for _, m := range hostview.Metrics {
				note := m.Long
				if compact {
					note = m.Short
				}
				metrics = append(metrics, nodeMetric{Metric: m, Stacked: compact, ID: id + "-" + m.ID, Node: item, Note: func() string { return note(cx, item()) }}.render(cx))
			}
			return core.View{Style: core.Style{Direction: core.Row, Gap: gap}, Children: metrics}
		}},
		core.Show{When: func() bool { return item().Status != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: id + "-runs", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 14, RowGap: 4}, Children: []core.Node{
				nodeCount(cx, lucide.MessagesSquare, func() string { return hostview.Sessions(cx, item()) }),
				nodeCount(cx, lucide.Cpu, func() string {
					if st := item().Status; st != nil && st.Workers != nil {
						return locales.NodeWorkers(cx, *st.Workers)
					}
					return ""
				}),
				nodeCount(cx, lucide.SquareTerminal, func() string {
					if st := item().Status; st != nil && st.Terminals > 0 {
						return locales.NodeTerminals(cx, st.Terminals)
					}
					return ""
				}),
				nodeCount(cx, lucide.HardDrive, func() string { return hostview.DiskFree(cx, item()) }),
			}}
		}},
		core.Show{When: func() bool { return item().Placement != nil }, Then: func(cx *core.Scope) core.Node {
			return nodePlacement(cx, id+"-placement", item)
		}},
		core.Show{When: func() bool { c := item().Cluster; return c != nil && c.BalancerPID != 0 }, Then: func(cx *core.Scope) core.Node {
			return nodeDaemons(cx, app, id+"-cluster", item, compact)
		}},
	}}
}

// nodePlacement says whether the daemon gets tasks that are placed automatically, or what holds them back, how much of its limits is used, and the limits.
func nodePlacement(cx *core.Scope, id string, item func() state.Node) core.Node {
	colors := ui.ColorsOf(cx)
	place := func() protocol.PlacementHost {
		if p := item().Placement; p != nil {
			return *p
		}
		return protocol.PlacementHost{}
	}
	// A daemon that has not told its load has no counts.
	count := func(icon phone.Icon, text func(l protocol.HostLoad) string) core.Node {
		return nodeCount(cx, icon, func() string {
			if l := place().Load; l != nil {
				return text(*l)
			}
			return ""
		})
	}
	tone := func() core.Color {
		switch p := place(); {
		case p.Reason != "":
			return theme.StatusWarning(cx.Dark())
		case p.Next:
			return colors.Accent()
		}
		return colors.Muted()
	}
	return core.View{TestID: id, Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 14, RowGap: 4}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
			theme.Icon(lucide.Route, 13, tone),
			core.Text{TestID: id + "-state", ContentFunc: func() string { return hostview.PlacementWords(cx, place()) }, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(tone)},
		}},
		count(lucide.CirclePlus, func(l protocol.HostLoad) string { return hostview.FreeSlots(cx, l) }),
		count(lucide.Gauge, func(l protocol.HostLoad) string { return locales.PlacementUsed(cx, hostview.Percent(100*l.Score)) }),
		count(lucide.Bot, func(l protocol.HostLoad) string {
			return locales.PlacementSessions(cx, strconv.Itoa(l.Running+l.Reserved), strconv.Itoa(l.Caps.MaxSessions))
		}),
		count(lucide.ListOrdered, func(l protocol.HostLoad) string {
			if l.Queued > 0 {
				return locales.PlacementQueued(cx, strconv.Itoa(l.Queued))
			}
			return ""
		}),
		count(lucide.SlidersHorizontal, func(l protocol.HostLoad) string {
			return locales.PlacementLimits(cx, hostview.Percent(float64(l.Caps.MaxCPUPercent)), hostview.Percent(float64(l.Caps.MaxMemoryPercent)), state.FormatBytes(uint64(l.Caps.MinFreeDiskGB)<<30))
		}),
	}}
}

func nodeText(text func() string, color func() core.Color, lines int, height core.Points) core.Node {
	return core.Text{ContentFunc: text, MaxLines: lines, Style: core.Style{FontSize: 12, LineHeight: height, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(color)}
}

// nodeCount is one thing the daemon has, with its icon; nothing while text is empty.
func nodeCount(cx *core.Scope, icon phone.Icon, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
			theme.Icon(icon, 13, colors.Muted),
			core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{nodeText(text, colors.Muted, 2, 16)}},
		}}
	}}
}

// nodeMetric is a live reading: its value now, and a chart of the last minute from zero to the top of the reading.
type nodeMetric struct {
	hostview.Metric
	ID   string
	Node func() state.Node
	Note func() string
	// Stacked puts the chart under the number, for a narrow card.
	Stacked bool
}

func (m nodeMetric) render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	level := func() hostview.Level { return m.Read(m.Node()).Level() }
	high := func() bool { return level() != hostview.Fine }
	tone := func() core.Color {
		switch level() {
		case hostview.Critical:
			return theme.StatusDanger(cx.Dark())
		case hostview.High:
			return theme.StatusWarning(cx.Dark())
		}
		return colors.Accent()
	}
	value := func() string {
		return cmp.Or(m.Last(m.Node()), "–")
	}
	label := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{
		nodeText(func() string { return m.Label(cx) }, colors.Muted, 1, 16),
		// The colour alone would not tell a high reading.
		core.Show{When: high, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.TriangleAlert, 12, tone) }},
	}}
	number := core.Text{TestID: m.ID + "-value", ContentFunc: value, MaxLines: 1, Style: core.Style{FontSize: 22, LineHeight: 28, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Text)}
	chart := core.Canvas{ElementsHidden: true, Style: core.Style{Height: core.Pt(30)}, Draw: func(d *core.Drawing, size core.Size) {
		r := m.Read(m.Node())
		drawNodeChart(d, size, r.Values, r.Top, tone(), ui.Alpha(colors.Text(), .12))
	}}
	note := nodeText(m.Note, colors.Muted, 1, 16)
	style := core.Style{Gap: 2, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
	if m.Stacked {
		chart.Style.Width, chart.Style.Margin = core.Pct(100), core.Edges{Top: 2, Bottom: 3}
		return core.View{TestID: m.ID, Style: style, Children: []core.Node{label, number, chart, note}}
	}
	// The number keeps its width as it changes, so the chart beside it stands still.
	number.Style.Width = core.Pt(62)
	chart.Style.FlexGrow, chart.Style.FlexBasis, chart.Style.MinWidth = 1, core.Pt(0), core.Pt(0)
	return core.View{TestID: m.ID, Style: style, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{label, note}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{number, chart}},
	}}
}

// drawNodeChart draws the readings as a line over a light fill, the newest at the right edge under a dot. The chart is as wide as NodeHistory readings, so a line that just began grows from the right.
func drawNodeChart(d *core.Drawing, size core.Size, values []float64, top float64, line, base core.Color) {
	const pad = 3
	w, h := float32(size.Width)-2*pad, float32(size.Height)-pad-1
	d.SetFillColor(base).BeginPath().Rect(0, float32(size.Height)-1, float32(size.Width), 1).Fill()
	if len(values) == 0 || w <= 0 {
		return
	}
	at := func(i int) (x, y float32) {
		x = pad + w*float32(state.NodeHistory-len(values)+i)/float32(state.NodeHistory-1)
		return x, pad + (h-pad)*float32(1-math.Min(math.Max(values[i]/top, 0), 1))
	}
	path := func() {
		for i := range values {
			if x, y := at(i); i == 0 {
				d.MoveTo(x, y)
			} else {
				d.LineTo(x, y)
			}
		}
	}
	endX, endY := at(len(values) - 1)
	if len(values) > 1 {
		startX, _ := at(0)
		d.SetFillColor(ui.Alpha(line, .14)).BeginPath()
		path()
		d.LineTo(endX, float32(size.Height)-1).LineTo(startX, float32(size.Height)-1).Fill()
		d.SetStrokeColor(line).SetLineWidth(1.75).BeginPath()
		path()
		d.Stroke()
	}
	d.SetFillColor(line).BeginPath().Ellipse(endX, endY, 2.75, 2.75).Fill()
}
