//go:build !js

package shell

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkShellResizeWithinBreakpoint measures window resize cost when crossing no layout breakpoint.
func BenchmarkShellResizeWithinBreakpoint(b *testing.B) {
	app, _ := startShellBench(b, 1280, 800)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		w := core.Points(1220 + (i % 100))
		app.Resize(w, 800)
		app.Settle()
	}
}

// BenchmarkShellProjectsUpdateInSettings measures reactive fan-out when unrelated Workspaces/Projects update while on Settings.
func BenchmarkShellProjectsUpdateInSettings(b *testing.B) {
	app, s := startShellBench(b, 1280, 800)
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("WS %d", i)}
	}
	app.Post(func() {
		s.Workspaces.Set(workspaces)
		s.SelectedWorkspaceID.Set("ws-000")
		s.ActiveNav.Set(state.NavSettings)
	})
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.Workspace, len(workspaces))
		copy(next, workspaces)
		next[100].Title = fmt.Sprintf("WS 100 rev %d", i)
		app.Post(func() { s.Workspaces.Set(next) })
		app.Settle()
	}
}

func startShellBench(b *testing.B, width, height core.Points) (*nsgotest.App, *state.AppState) {
	b.Helper()
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{App: s}
	}, nsgotest.Size(width, height), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s
}

func BenchmarkCompassDraw(b *testing.B) {
	d := core.NewDrawing(nil)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d.Reset()
		drawCompass(d, "plaza")
	}
}
