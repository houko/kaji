package sidebar

import (
	"math"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostPressureNotice is the single sidebar notice shown while the active host runs short of memory, disk or CPU. It names the heaviest process trees with a Stop that asks first, and can be hidden on this device until the episode clears, for an hour or until tomorrow (T3 Code SidebarHostPressureWarning).
func hostPressureNotice(cx *core.Scope, app *state.AppState, onDismiss func()) core.Node {
	res := app.Resources
	dismiss := func() {
		if onDismiss != nil {
			onDismiss()
		}
	}
	return core.Show{
		When: func() bool { return res.Notice() != nil },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			hideOpen := core.NewSignal(cx, false)
			notice := func() *protocol.HostPressure {
				if p := res.Notice(); p != nil {
					return p
				}
				return &protocol.HostPressure{}
			}
			tone := func() core.Color {
				if notice().Severity == protocol.PressureSevere {
					return theme.StatusDanger(cx.Dark())
				}
				return theme.StatusWarning(cx.Dark())
			}
			return core.View{
				TestID: "host-pressure-notice",
				Style: core.Style{
					Margin:       core.Symmetric(6, 8),
					Padding:      core.Edges{Top: 8, Bottom: 8, Left: 10, Right: 4},
					CornerRadius: 10,
					BorderWidth:  1,
					Gap:          6,
					FlexShrink:   core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: ui.Alpha(tone(), 0.10), BorderColor: ui.Alpha(tone(), 0.35)}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7},
						Children: []core.Node{
							theme.Icon(lucide.TriangleAlert, 14, tone),
							core.Text{
								ContentFunc: func() string { return pressureTitle(cx, notice().Kind) },
								Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							motion.Menu{
								TestID:       "host-pressure-hide",
								LabelFunc:    func() string { return locales.PressureHide(cx) },
								Open:         hideOpen.Get,
								OnOpenChange: func(o bool, _ base.Reason) { hideOpen.Set(o) },
								// The menu owns the trigger's press, so the face is a plain view.
								Face: motion.MenuFace{
									Style:    core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6, FlexShrink: core.NoShrink},
									Children: []core.Node{theme.Icon(lucide.X, 13, colors.Muted)},
								},
								Children: pressureHideItems(cx, app, func() { hideOpen.Set(false); dismiss() }),
							},
						},
					},
					core.Each(func() []protocol.ResourceUsage { return notice().Heaviest },
						func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.WorkspaceID + "/" + u.ID },
						func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
							return pressureRow(cx, app, notice, item, dismiss)
						}),
				},
			}
		},
	}
}

// pressureRow names one heavy process tree with the amount it uses of the scarce resource and a Stop.
func pressureRow(cx *core.Scope, app *state.AppState, notice func() *protocol.HostPressure, item func() protocol.ResourceUsage, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	amount := func() string { return pressureAmount(cx, notice().Kind, item()) }
	return core.View{
		TestID: "host-pressure-row-" + item().ID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 21}},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return item().Name },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			theme.Textf(amount, 11.5, ui.Regular, colors.Muted),
			motion.Action{
				TestID:   "host-pressure-stop-" + item().ID,
				TextFunc: func() string { return locales.PressureStop(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress: func() {
					if onDismiss != nil {
						onDismiss()
					}
					app.Resources.ConfirmEnd(item())
				},
			},
		},
	}
}

func pressureTitle(cx *core.Scope, kind string) string {
	switch kind {
	case protocol.PressureDisk:
		return locales.PressureDiskTitle(cx)
	case protocol.PressureCPU:
		return locales.PressureCPUTitle(cx)
	}
	return locales.PressureMemoryTitle(cx)
}

// pressureHideItems are the choices of how long to hide the notice on this device, each calling chosen.
func pressureHideItems(cx *core.Scope, app *state.AppState, chosen func()) []core.Node {
	item := func(span, testID string, label func() string) core.Node {
		return motion.MenuItem{TestID: testID, TextFunc: label, OnSelect: func() {
			app.Resources.DismissNotice(span)
			chosen()
		}}
	}
	return []core.Node{
		item(state.PressureHideUntilClear, "host-pressure-hide-clear", func() string { return locales.PressureHideUntilClear(cx) }),
		item(state.PressureHideHour, "host-pressure-hide-hour", func() string { return locales.PressureHideHour(cx) }),
		item(state.PressureHideTomorrow, "host-pressure-hide-tomorrow", func() string { return locales.PressureHideTomorrow(cx) }),
	}
}

// pressureAmount is how much of the scarce resource a process tree uses.
func pressureAmount(cx *core.Scope, kind string, u protocol.ResourceUsage) string {
	if kind == protocol.PressureCPU {
		return locales.MachineCPU(cx, usageview.FormatPercent(math.Round(u.CPUPercent)))
	}
	return state.FormatBytes(u.MemoryBytes)
}
