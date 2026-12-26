//go:build !js

package shell

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func startShell(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{App: s}
	}, append([]nsgotest.Option{nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`})}, opts...)...)
	app.Settle()
	return app, s
}

// The desktop has one shell: a window as narrow as a phone keeps its pages and gets none of the phone's.
func TestNarrowWindowStaysTheDesktop(t *testing.T) {
	app, s := startShell(t, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
	for _, width := range []core.Points{1280, 420} {
		app.Resize(width, 800)
		app.Settle()
		if s.CompactLayout.GetUntracked() {
			t.Errorf("%v points turned the phone's navigation on", width)
		}
		for _, id := range []string{"tab-bar", "tab-spaces"} {
			if app.Exists("id:" + id) {
				t.Errorf("%v points show the phone's %s", width, id)
			}
		}
	}
	app.Post(func() { s.ActiveNav.Set(state.NavSettings) })
	app.Settle()
	if got := s.Shell.PhoneRoutes(); len(got) != 0 {
		t.Errorf("the desktop pushes pages: %v", got)
	}
	if app.Exists("id:settings-list") || !app.Exists("id:settings-constellation") {
		t.Error("a narrow window shows the phone's list of settings")
	}
	app.Post(func() { s.UsageOpen.Set(true) })
	app.Settle()
	if !app.Exists("id:usage-modal") {
		t.Error("a narrow window does not open the usage")
	}
}

// A window narrowed in the company office and widened again is still in the office.
func TestOfficeSurvivesANarrowWindow(t *testing.T) {
	app, s := startShell(t, nsgotest.Size(1280, 800), nsgotest.Idiom(core.IdiomDesktop))
	app.Post(func() { s.ActiveNav.Set(state.NavStudio) })
	app.Settle()
	app.Resize(420, 800)
	app.Settle()
	app.Resize(1280, 800)
	app.Settle()
	if nav := s.ActiveNav.GetUntracked(); nav != state.NavStudio {
		t.Fatalf("the window came back at %q", nav)
	}
}
