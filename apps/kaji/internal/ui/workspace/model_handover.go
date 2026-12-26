package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ModelHandoverText says which model took over from which one in row it.
func ModelHandoverText(cx *core.Scope, app *state.AppState, it protocol.TimelineItem) string {
	return locales.ModelHandover(cx, app.ModelTitle(it.FromProvider, it.Handover.FromModel), app.ModelTitle(it.ToProvider, it.Handover.ToModel))
}

// modelHandoverRow says which model went on with a turn, which one it took over from and why. Such a row never changes once appended.
func modelHandoverRow(cx *core.Scope, app *state.AppState, it protocol.TimelineItem) core.Node {
	warning := func() core.Color { return theme.StatusWarning(cx.Dark()) }
	h := *it.Handover
	children := []core.Node{core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			theme.Icon(lucide.ArrowRightLeft, 13, warning),
			theme.Textf(func() string { return ModelHandoverText(cx, app, it) }, 11.5, ui.Regular, warning),
		},
	}}
	if h.Error != "" {
		children = append(children, core.Text{
			ContentFunc: func() string { return h.Error },
			Style:       core.Style{FontSize: 11.5, TextAlign: core.TextAlignCenter},
			StyleFunc:   func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Muted()} },
		})
	}
	return core.View{
		TestID:   "model-handover-row",
		Style:    core.Style{AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(4, 8)},
		Children: children,
	}
}
