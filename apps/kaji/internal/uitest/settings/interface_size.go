//go:build !js

package settings

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// textShows waits until find's text is laid out at size.
func textShows(t *testing.T, app *nsgotest.App, what string, find func() *nsgotest.View, size core.Points) {
	t.Helper()
	var got core.Points
	app.WaitUntil(3*time.Second, func() bool {
		got = find().TextStyle.Font.Size
		return math.Abs(float64(got-size)) < .05
	})
	if math.Abs(float64(got-size)) >= .05 {
		t.Fatalf("%s is laid out at %v points, want %v", what, got, size)
	}
}

// InterfaceSize chooses an interface size on a computer: the texts of every window follow it at once and on top of the system's text size, and the default leaves the layout as it was.
func InterfaceSize(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	view := func(cx *core.Scope) core.Node {
		root := shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		st = root.(shell.Root).App
		return root
	}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}
	// On Linux and Windows a test sees the app's other windows only when it starts the app as main does.
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, nsgotest.Size(1280, 820), nsgotest.Environment(env), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 10*time.Second)
	app.Post(func() { st.Shell.OpenWindowWithWS("") })
	var other *nsgotest.Surface
	app.WaitUntil(5*time.Second, func() bool {
		for _, s := range app.Surfaces() {
			if c := s.Config(); c.Kind == nsgotest.SurfaceWindow && !c.Main && len(s.Query("id:nav-settings")) > 0 {
				other = s
			}
		}
		return other != nil
	})
	if other == nil {
		t.Fatal("no second window")
	}
	const label = "id:settings-item-appearance.code-size >> text:Code size"
	fixture.OpenSettingsSection(app, state.SettingsAppearance)
	other.Press("id:nav-settings")
	other.WaitFor("id:screen-settings", 3*time.Second)
	other.Press("id:settings-nav-appearance")
	other.WaitFor(label, 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()

	here, there := func() *nsgotest.View { return app.Find(label) }, func() *nsgotest.View { return other.Find(label) }
	written, layout := here().TextStyle.Font.Size, app.Dump()
	if got := fixture.ReadState(app, func() float32 { return st.Scope.Env().FontScale() }); got != 1 {
		t.Fatalf("texts are scaled by %v at the default size", got)
	}
	choose := func(option string) {
		t.Helper()
		app.Press("id:settings-interface-size")
		app.Press("id:settings-interface-size-" + option)
		app.Settle()
	}
	choose("3")
	textShows(t, app, "the window's text at 16 points", here, written*16/14)
	textShows(t, app, "the other window's text at 16 points", there, written*16/14)
	app.Screenshot("interface-size/desktop-16")
	choose("0")
	textShows(t, app, "the window's text at 13 points", here, written*13/14)
	textShows(t, app, "the other window's text at 13 points", there, written*13/14)
	if fixture.Headless() {
		env.FontScale = 1.5
		app.SetEnvironment(env)
		textShows(t, app, "the text at 13 points and one and a half times the system's size", here, written*1.5*13/14)
		env.FontScale = 1
		app.SetEnvironment(env)
	}
	choose("1")
	textShows(t, app, "the other window's text at 14 points", there, written)
	fixture.ExpireToasts(app)
	app.Settle()
	if got := app.Dump(); fixture.Headless() && got != layout {
		t.Errorf("14 points do not bring the layout back:\n%s\nwant\n%s", got, layout)
	}

	choose("3")
	fixture.LeaveSettings(app)
	demo := app.WaitFor("id:sidebar-empty-demo", 3*time.Second)
	right := func(b core.Bounds) core.Points { return b.Origin.X + b.Size.Width }
	row, button, text := demo.Parent.WindowFrame(), demo.WindowFrame(), app.Find("id:sidebar-empty-demo >> text:/\\w/").WindowFrame()
	if right(button) > right(row)+.5 || text.Origin.X < button.Origin.X+6 || right(text) > right(button)-6 {
		t.Errorf("the empty sidebar's second button does not fit at 16 points: row %v, button %v, label %v", row, button, text)
	}
}

// InterfaceSizePhone chooses the largest interface size on a phone, where it multiplies the system's text size, and the default again.
func InterfaceSizePhone(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Simulated: true, Idiom: core.IdiomPhone, Locale: "en", FontScale: 1.2, SafeArea: core.Edges{Top: 47, Bottom: 34}}), fixture.EnglishStorage(nil))
	app.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(app, "tab-settings")
	app.ScrollIntoView("id:settings-nav-appearance")
	app.Settle()
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-page-appearance", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	label := func() *nsgotest.View {
		return app.Find("id:settings-item-appearance.interface-size >> text:Interface size")
	}
	choose := func(option string) {
		t.Helper()
		app.Press("id:settings-interface-size")
		app.WaitFor("id:settings-choice", 3*time.Second)
		app.Settle()
		app.Press("id:settings-interface-size-" + option)
		app.WaitFor("id:settings-page-appearance", 3*time.Second)
		app.Settle()
	}
	app.ScrollIntoView("id:settings-interface-size")
	app.Settle()
	system, layout := label().TextStyle.Font.Size, app.Dump()
	choose("3")
	textShows(t, app, "a phone's text at 16 points", label, system*16/14)
	app.Screenshot("interface-size/phone-16")
	choose("1")
	textShows(t, app, "a phone's text at 14 points", label, system)
	if got := app.Dump(); fixture.Headless() && got != layout {
		t.Errorf("14 points do not bring the layout back:\n%s\nwant\n%s", got, layout)
	}
}
