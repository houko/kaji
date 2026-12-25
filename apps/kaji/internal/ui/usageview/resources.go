package usageview

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MachineSummary writes a host's machine status on one line: load (or CPU where there is no load average), free memory, free disk, battery, idle time and running sessions. Unknown fields are left out.
func MachineSummary(cx *core.Scope, st protocol.MachineStatus) string {
	var buf [6]string
	parts := buf[:0]
	switch {
	case st.Load1 != nil:
		parts = append(parts, locales.MachineLoad(cx, strconv.FormatFloat(*st.Load1, 'f', 2, 64)))
	case st.CPUBusyPercent != nil:
		parts = append(parts, locales.MachineCPU(cx, FormatPercent(math.Round(*st.CPUBusyPercent))))
	}
	if st.MemoryAvailable != nil && st.MemoryTotal != nil {
		parts = append(parts, locales.MachineMemory(cx, state.FormatBytes(*st.MemoryAvailable), state.FormatBytes(*st.MemoryTotal)))
	}
	if d, ok := st.LowestDiskFree(); ok {
		parts = append(parts, locales.MachineDisk(cx, state.FormatBytes(d.Free)))
	}
	if st.OnBattery != nil && *st.OnBattery {
		parts = append(parts, locales.MachineOnBattery(cx))
	}
	if st.IdleSeconds != nil && *st.IdleSeconds >= 60 {
		parts = append(parts, locales.MachineIdle(cx, formatDuration(cx, time.Duration(*st.IdleSeconds)*time.Second)))
	}
	if st.RunningSessions > 0 {
		parts = append(parts, locales.MachineSessionsRunning(cx, st.RunningSessions))
	}
	return strings.Join(parts, " · ")
}

// Resources is the Usage screen's Resources tab: the memory and CPU of every session, terminal and script process tree grouped by project and workspace, with a sort and an End that asks first (Orca resource manager).
func Resources(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	res := app.Resources
	// Load on open and again when the active host changes.
	cx.Effect(func() {
		_ = app.ServerInfo.Get()
		cx.Untrack(res.RefreshSnapshot)
	})
	groups := core.NewMemoFunc(cx, func() []state.ResourceGroup {
		snap := res.Snapshot.Get()
		if snap == nil {
			return nil
		}
		return state.GroupResourceUsage(snap.Usage, app.Workspaces.Get(), app.Projects.Get(), res.Sort.Get())
	}, nil).Get
	return core.View{
		TestID: "usage-resources",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap},
				Children: []core.Node{
					core.View{
						TestID: "usage-resources-machine",
						Style:  core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{core.Text{
							ContentFunc: func() string {
								if snap := res.Snapshot.Get(); snap != nil {
									return MachineSummary(cx, snap.Machine)
								}
								return ""
							},
							Style:     core.Style{FontSize: 12.5},
							StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
						}},
					},
					motion.Tabs[string]{
						TestID: "usage-resources-sort",
						Size:   ui.SizeSmall,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: state.ResourceSortMemory, Label: locales.ResourcesSortMemory(cx), TestID: "usage-resources-sort-memory"},
								{Value: state.ResourceSortCPU, Label: locales.ResourcesSortCPU(cx), TestID: "usage-resources-sort-cpu"},
								{Value: state.ResourceSortName, Label: locales.ResourcesSortName(cx), TestID: "usage-resources-sort-name"},
							}
						},
						Value:    res.Sort.Get,
						OnChange: res.Sort.Set,
					},
				},
			},
			core.Show{
				When: func() bool { return res.SnapshotErr.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "usage-resources-error", Children: []core.Node{theme.Textf(res.SnapshotErr.Get, 12, ui.Regular, colors.Muted)}}
				},
			},
			core.Show{
				When: func() bool { return res.Snapshot.Get() != nil && len(res.Snapshot.Get().Usage) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:   "usage-resources-empty",
						Style:    core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{theme.Textf(func() string { return locales.ResourcesEmpty(cx) }, 12.5, ui.Regular, colors.Muted)},
					}
				},
			},
			core.Each(groups, func(g state.ResourceGroup) string { return "group-" + g.Key },
				func(cx *core.Scope, group func() state.ResourceGroup, _ func() int) core.Node {
					return resourceGroup(cx, app, group)
				}),
		},
	}
}

// compact reports whether the window is a phone's width, where a group is a header over its rows.
func compact(cx *core.Scope) bool {
	w := cx.Env().Window().Width
	return w > 0 && w < theme.CompactBreakpoint
}

func resourceGroup(cx *core.Scope, app *state.AppState, group func() state.ResourceGroup) core.Node {
	colors := ui.ColorsOf(cx)
	title := func() string {
		g := group()
		switch {
		case g.Key == "":
			return locales.ResourcesOther(cx)
		case g.Project != "" && g.Project != g.Title:
			return g.Project + " · " + g.Title
		}
		return g.Title
	}
	return core.View{
		TestID: "usage-resources-group-" + group().Key,
		StyleFunc: func() core.Style {
			if compact(cx) {
				return core.Style{}
			}
			return core.Style{CornerRadius: 10, BorderWidth: 1, Overflow: core.Hidden, Background: colors.Surface(), BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(9, 14), Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					if compact(cx) {
						return core.Style{Padding: core.Symmetric(9, 0), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
					}
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Textf(title, 13, ui.Semibold, colors.Text),
					theme.Textf(func() string { return state.FormatBytes(group().Memory) }, 12, ui.Medium, colors.Muted),
				},
			},
			core.Each(func() []protocol.ResourceUsage { return group().Usage },
				func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.ID },
				func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
					return resourceRow(cx, app, item)
				}),
		},
	}
}

func resourceRow(cx *core.Scope, app *state.AppState, item func() protocol.ResourceUsage) core.Node {
	colors := ui.ColorsOf(cx)
	icon := func() *core.SVG {
		switch item().Kind {
		case protocol.ResourceKindTerminal:
			return lucide.SquareTerminal()
		case protocol.ResourceKindScript:
			return lucide.Play()
		}
		return lucide.Bot()
	}
	kind := func() string {
		switch item().Kind {
		case protocol.ResourceKindTerminal:
			return locales.ResourcesKindTerminal(cx)
		case protocol.ResourceKindScript:
			return locales.ResourcesKindScript(cx)
		}
		return locales.ResourcesKindSession(cx)
	}
	return core.View{
		TestID: "usage-resource-row-" + item().ID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(7, 14)},
		StyleFunc: func() core.Style {
			if compact(cx) {
				return core.Style{Padding: core.Symmetric(7, 0)}
			}
			return core.Style{}
		},
		Children: []core.Node{
			theme.Icon(icon, 14, colors.Muted),
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Name },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					theme.Textf(func() string {
						return kind() + " · " + locales.ResourcesProcesses(cx, item().Processes)
					}, 11.5, ui.Regular, colors.Muted),
				},
			},
			core.View{
				Style:    core.Style{Width: core.Pt(56), AlignItems: core.AlignEnd},
				Children: []core.Node{theme.Textf(func() string { return FormatPercent(math.Round(item().CPUPercent)) }, 12, ui.Regular, colors.Muted)},
			},
			core.View{
				Style:    core.Style{Width: core.Pt(72), AlignItems: core.AlignEnd},
				Children: []core.Node{theme.Textf(func() string { return state.FormatBytes(item().MemoryBytes) }, 12.5, ui.Medium, colors.Text)},
			},
			motion.Action{
				TestID:   "usage-resource-end-" + item().ID,
				TextFunc: func() string { return locales.ResourcesEnd(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { app.Resources.ConfirmEnd(item()) },
			},
		},
	}
}
