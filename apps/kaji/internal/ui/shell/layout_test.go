//go:build !js

package shell

import (
	"testing"
	"time"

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

// A tablet is wide and still has the phone's pages, so Usage is its page and not the desktop's dialog over it.
func TestTabletOpensUsageOnce(t *testing.T) {
	app, s := startShell(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	app.Settle()
	if n := len(app.Query("id:usage-modal")); n != 1 {
		t.Fatalf("Usage is open %d times", n)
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
