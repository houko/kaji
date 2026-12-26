//go:build !js

package mobile

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

func startRoot(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Root{App: s}
	}, append([]nsgotest.Option{nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`})}, opts...)...)
	app.Settle()
	return app, s
}

func TestPhoneRoutesWithAndWithoutAHost(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(844, 390), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:tabbar", 3*time.Second)
	host := s.ActiveHostID.GetUntracked()
	app.Post(func() { s.ActiveHostID.Set("") })
	app.WaitFor("id:campus-pair", 3*time.Second)
	app.WaitForGone("id:tabbar", 3*time.Second)
	app.Post(func() { s.ActiveHostID.Set(host) })
	app.WaitFor("id:tabbar", 3*time.Second)
	app.WaitForGone("id:campus-pair", 3*time.Second)
	if app.Exists("id:left-sidebar") {
		t.Fatal("desktop sidebar mounted in the phone layout")
	}
}

// A tablet is wide and still has the phone's pages, so Usage is its page and not the desktop's dialog over it.
func TestTabletOpensUsageOnce(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(1024, 768), nsgotest.Idiom(core.IdiomTablet))
	app.Post(func() { s.UsageOpen.Set(true) })
	app.WaitFor("id:usage-modal", 3*time.Second)
	app.Settle()
	if n := len(app.Query("id:usage-modal")); n != 1 {
		t.Fatalf("Usage is open %d times", n)
	}
}
