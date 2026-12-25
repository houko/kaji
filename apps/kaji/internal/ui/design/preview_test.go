//go:build !js

package design

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A generated file name is longer than the room a narrow pane leaves it.
func TestPreviewToolbarFits(t *testing.T) {
	const file = "designs/slides-4dsydm6wsvhx.html"
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/tmp/project"}})
		app.SelectedWorkspaceID.Set("ws-1")
		app.DesignDraft().ChangeSource(file)
		return Pane(cx, app)
	}, nsgotest.Size(900, 700), nsgotest.Environment(core.Environment{HasWebView: true}))
	for _, width := range []core.Points{900, 700, 620, 400, 320} {
		ui.Resize(width, 700)
		ui.Settle()
		right := core.Points(0)
		for _, id := range []string{"design-gallery", "design-new", "design-refresh", "design-source", "design-width", "design-interactive", "design-implement"} {
			f := ui.Find("id:" + id).WindowFrame()
			if f.Origin.X < right || f.Origin.X+f.Size.Width > width {
				t.Errorf("at %v wide, %s is at %v to %v, after a control that ends at %v", width, id, f.Origin.X, f.Origin.X+f.Size.Width, right)
			}
			right = f.Origin.X + f.Size.Width
		}
	}
}
