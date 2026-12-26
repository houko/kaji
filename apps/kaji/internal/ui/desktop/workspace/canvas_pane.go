package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// canvasButton opens the canvas of a painting swarm from the document strip.
func canvasButton(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { return app.CanvasSession() != "" && app.ActivePane.Get() != state.PaneCanvas },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			label := func() string { return locales.PaneCanvas(cx) }
			return motion.Button{
				TestID: "btn-canvas", LabelFunc: label,
				OnPress:  func(core.PressEvent) { app.OpenPane(state.PaneCanvas) },
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink, Gap: 5, Padding: core.Symmetric(4, 8)},
				Children: []core.Node{theme.Icon(lucide.Palette, 14, colors.Accent), theme.Textf(label, 12, ui.Medium, colors.Text)},
			}
		},
	}
}
