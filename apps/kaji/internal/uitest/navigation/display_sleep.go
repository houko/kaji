//go:build !js

package navigation

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DisplaySleep checks that nothing Kaji draws keeps the display on: the campus, the office, the city, the beach, and the canvas of a swarm at work on a desktop and on a phone.
func DisplaySleep(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("only the headless platform records what keeps the display on")
	}
	// AwakeHolds has every hold the app ever took, also one that lasted for a frame.
	none := func(t *testing.T, app *nsgotest.App, scene string) {
		t.Helper()
		app.Advance(3 * time.Second)
		if len(app.AwakeHolds) != 0 {
			t.Errorf("%s keeps the display on: %+v", scene, app.AwakeHolds)
		}
	}
	for _, place := range []struct{ travel, scene string }{{"travel-city", "city-street"}, {"travel-beach", "beach-scene"}} {
		t.Run(place.scene, func(t *testing.T) {
			// Storage without the tools preference starts on the campus.
			app, _ := fixture.StartTestApp(t, 1440, 960, nsgotest.NoGPU(), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
			app.WaitFor("id:campus-map", 10*time.Second)
			none(t, app, "the campus")
			app.Press("id:sky-compass")
			app.WaitFor("id:"+place.travel, 6*time.Second)
			app.Settle()
			app.Press("id:" + place.travel)
			app.WaitFor("id:"+place.scene, 5*time.Second)
			none(t, app, place.scene)
		})
	}

	start := func(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState, func(protocol.CreateWorkspaceRequest) string) {
		d := fixture.StartTestDaemon(t)
		fixture.SetUpCompany(t, d)
		cl := fixture.DialTestDaemon(t, d)
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
			return shell.Root{App: st}
		}, append(opts, nsgotest.NoGPU(), fixture.EnglishStorage(nil))...)
		fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })
		return app, st, func(req protocol.CreateWorkspaceRequest) string {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cfg, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg.SwarmMaxLoad = 1_000_000 // whatever else this computer does
			if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			res, err := cl.CreateWorkspace(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			return res.Workspace.ID
		}
	}
	t.Run("office", func(t *testing.T) {
		app, st, _ := start(t, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
		app.Post(func() { st.ActiveNav.Set(state.NavStudio) })
		app.WaitFor("id:studio-floor", 10*time.Second)
		app.WaitForGone("id:studio-loading", 8*time.Second)
		none(t, app, "the office")
	})
	for _, device := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"canvas on a desktop", []nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop)}},
		{"canvas on a phone", []nsgotest.Option{nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone)}},
	} {
		t.Run(device.name, func(t *testing.T) {
			app, st, create := start(t, device.opts...)
			id := create(protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Sunset", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Lead painter"}, InitialPrompt: "Paint a small sunset with a swarm"})
			fixture.WaitState(t, app, 15*time.Second, func() bool {
				return slices.ContainsFunc(st.Workspaces.Get(), func(ws protocol.Workspace) bool { return ws.ID == id })
			})
			app.Post(func() { st.SelectWorkspace(id) })
			fixture.WaitState(t, app, 15*time.Second, func() bool { return st.CanvasSession() != "" })
			app.Post(func() { st.OpenWorkspacePane(id, state.PaneCanvas) })
			app.WaitFor("id:canvas-picture", 5*time.Second)
			app.WaitForGone("label:Canvas, 0 workers at work", 10*time.Second)
			none(t, app, "the "+device.name)
		})
	}
}
