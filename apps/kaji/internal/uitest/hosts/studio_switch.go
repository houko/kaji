//go:build !js

package hosts

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioHostSwitch adds and switches hosts from the Studio's company panel, which shows the company of the active host alone.
func StudioHostSwitch(t *testing.T) {
	opts := []nsgotest.Option{fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.NoGPU())
	}
	local := fixture.StartTestDaemon(t)
	company := fixture.SetUpCompany(t, local)
	company.Floors = 2
	if _, err := fixture.DialTestDaemon(t, local).SetStudioProfile(t.Context(), company); err != nil {
		t.Fatal(err)
	}
	remote := startRemoteHost(t, "billing-api")
	fixture.SetUpCompany(t, remote)

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, opts...)
	floors := func(n int) func() bool {
		return func() bool { return st.StudioCompany.Loaded.Get() && st.StudioCompany.Profile.Get().Floors == n }
	}
	// The opening fade runs on the game's clock, which a native wait does not advance.
	opened := func() {
		t.Helper()
		if !fixture.Headless() {
			for range 24 {
				if !app.Exists("id:studio-loading") {
					break
				}
				app.Advance(time.Second / 3)
			}
		}
		app.WaitForGone("id:studio-loading", 8*time.Second)
	}
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })
	app.Post(func() { st.ActiveNav.Set(state.NavStudio) })
	app.WaitFor("id:studio-host", 10*time.Second)
	opened()
	fixture.WaitState(t, app, 5*time.Second, floors(2))
	app.Screenshot("studio-host/panel")

	// The menu adds a host, and the Studio moves to it.
	app.Press("id:studio-host")
	app.WaitFor("id:host-menu-local", 3*time.Second)
	app.Settle()
	app.Screenshot("studio-host/menu")
	app.Press("id:host-menu-add-host")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-name", "Mac Studio")
	app.Type("id:add-host-url", remote.WSURL())
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)
	app.WaitFor("id:studio-host >> text:Mac Studio", 10*time.Second)
	fixture.WaitState(t, app, 10*time.Second, floors(protocol.DefaultStudioProfile().Floors))
	opened()
	app.Screenshot("studio-host/switched")

	added := fixture.ReadState(app, st.ActiveHostID.Get)

	// The folded panel keeps the switcher, and choosing the first host brings its company back.
	app.Press("id:studio-collapse")
	app.WaitFor("id:studio-hud-expand", 4*time.Second)
	app.Settle()
	app.Screenshot("studio-host/folded")
	app.Press("id:studio-host")
	app.Press("id:host-menu-local")
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ActiveHostID.Get() == "local" && floors(2)() })

	// A host that cannot be reached says so and does not show the company of the host the app left.
	remote.Close()
	app.WaitFor("id:studio-host", 6*time.Second)
	opened()
	app.Press("id:studio-host")
	app.WaitFor("id:host-menu-"+added, 3*time.Second)
	app.Press("id:host-menu-" + added)
	fixture.WaitState(t, app, 10*time.Second, func() bool {
		return st.ActiveHostID.Get() != "local" && st.ConnStatus.Get() != "connected" && st.ConnStatus.Get() != "connecting"
	})
	if fixture.ReadState(app, st.StudioCompany.Loaded.Get) {
		t.Fatal("the unreachable host shows the company of the host the app left")
	}
	// The way back to a reachable host stays on screen.
	opened()
	app.WaitFor("id:studio-host", 3*time.Second)
	app.Settle()
	app.Screenshot("studio-host/offline")
}

// LocalHostName checks that this computer is named in the interface's language, also after the language changes.
func LocalHostName(t *testing.T) {
	local := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, local)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(map[string]string{"kaji.language": `{"version":0,"value":"zh-Hans"}`}))
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })
	app.WaitFor("id:btn-host-status >> text:本机", 5*time.Second)
	app.Settle()
	app.Screenshot("local-host-name")
	for language, name := range map[string]string{"en": "Local", "ja": "ローカル", "zh-Hans": "本机"} {
		app.Post(func() { _ = st.LanguagePref.Set(language) })
		app.WaitFor("id:btn-host-status >> text:"+name, 5*time.Second)
	}
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-local", 3*time.Second)
}
