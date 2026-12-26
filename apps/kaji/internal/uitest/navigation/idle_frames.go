//go:build !js

package navigation

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// commitCount counts the commits a trace prints.
type commitCount int

func (c *commitCount) Write(p []byte) (int, error) {
	*c += commitCount(strings.Count(string(p), "── "))
	return len(p), nil
}

// IdleScreens checks what each main screen asks of a 120 Hz display while nothing happens: the work screens rest, and the living scenes slow down until the player moves.
func IdleScreens(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("a native host drives its own display frames")
	}
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	var st *state.AppState
	var cx *core.Scope
	var commits commitCount
	app := nsgotest.Start(t, func(scope *core.Scope) core.Node {
		cx = scope
		st = state.NewAppState(scope, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.NoGPU(), nsgotest.DisplayRate(120), nsgotest.Trace(&commits), fixture.EnglishStorage(nil))
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })

	// A commit now and then is a clock or a daemon event; a screen that draws by itself commits every frame.
	rests := func(screen string) {
		t.Helper()
		app.Advance(10 * time.Second)
		before := commits
		if before == 0 {
			t.Fatal("the trace counted no commits while the app started")
		}
		app.Advance(5 * time.Second)
		if n := commits - before; n > 25 {
			t.Errorf("idle %s committed %d times in 5 seconds", screen, n)
		}
	}
	app.WaitFor("id:home-surface", 10*time.Second)
	rests("home")
	app.Post(func() { st.ActiveNav.Set(state.NavSettings) })
	app.WaitFor("id:screen-settings", 5*time.Second)
	rests("settings")
	app.Post(func() { st.ActiveNav.Set(state.NavHome) })
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	rests("thread")

	// A gpu.View renders on each display frame the surface gets, as this counter does.
	frames := 0
	var count func(time.Time)
	count = func(time.Time) { frames++; cx.RequestAnimationFrame(count) }
	rate := func() int {
		before := frames
		app.Advance(2 * time.Second)
		got := (frames - before) / 2
		t.Logf("%d frames a second", got)
		return got
	}
	app.Post(func() { st.ActiveNav.Set(state.NavStudio) })
	app.WaitFor("id:studio-floor", 10*time.Second)
	app.WaitForGone("id:studio-loading", 8*time.Second)
	app.Advance(5 * time.Second)
	app.Post(func() { cx.RequestAnimationFrame(count) })
	if got := rate(); got > 32 {
		t.Errorf("the idle office draws %d frames a second", got)
	}
	app.KeyDown("e")
	app.Advance(time.Second / 4)
	if got := rate(); got < 55 || got > 65 {
		t.Errorf("the office draws %d frames a second while the camera turns, want 60", got)
	}
	app.KeyUp("e")
	app.Advance(time.Second)
	if got := rate(); got > 32 {
		t.Errorf("the office draws %d frames a second after the camera stopped", got)
	}
	app.SetIdleTime(5 * time.Minute)
	app.Advance(2 * time.Minute)
	if got := rate(); got > 12 {
		t.Errorf("the office draws %d frames a second while nobody is at the computer, want 10", got)
	}
	app.SetIdleTime(0)
	app.Advance(2 * time.Second)
	if got := rate(); got < 25 || got > 32 {
		t.Errorf("the office draws %d frames a second once somebody is back, want 30", got)
	}
}
