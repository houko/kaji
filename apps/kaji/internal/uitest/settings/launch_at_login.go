//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// SettingsLaunchAtLogin: Kaji does not start at login until the user turns it on, the switch follows the system's own settings once the user comes back from them, it says so when the system keeps it off, and whether it then opens its window can be chosen only while it is on.
func SettingsLaunchAtLogin(t *testing.T) {
	const toggle = "id:settings-launch-at-login"
	app, st := startSettingsApp(t, 1280, 820, nil)
	app.WaitFor("id:home-surface", 5*time.Second)
	app.Post(func() { st.OpenSetting("general.launch-at-login") })
	app.WaitFor("id:settings-page-general >> "+toggle, 3*time.Second)
	if !fixture.Headless() {
		// The system of a test's computer is not to start Kaji at login.
		app.Screenshot("settings/launch-at-login")
		return
	}
	expect := func(want bool) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool { return app.Find(toggle).Props.Checked == want })
	}
	if app.Find(toggle).Props.Checked || app.LaunchAtLogin {
		t.Fatal("Kaji starts at login before the user turned it on")
	}
	if app.Enabled("id:settings-start-hidden") {
		t.Fatal("the choice for a start at login is offered while Kaji does not start at login")
	}
	app.Advance(1500 * time.Millisecond)
	app.Press(toggle)
	expect(true)
	if !app.LaunchAtLogin {
		t.Fatal("the switch is on and the system does not start Kaji at login")
	}
	const hidden = "id:settings-start-hidden"
	if app.Find(hidden).Props.Checked {
		t.Fatal("a start at login opens no window before the user asked for that")
	}
	app.Press(hidden)
	app.WaitUntil(3*time.Second, func() bool { return app.Find(hidden).Props.Checked })
	app.Screenshot("settings/launch-at-login")

	// The user removes Kaji in the system's settings and comes back.
	away := func() {
		app.LaunchAtLogin = false
		env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Lifecycle: core.LifecycleInactive}
		app.SetEnvironment(env)
		env.Lifecycle = core.LifecycleActive
		app.SetEnvironment(env)
	}
	away()
	expect(false)

	// The system keeps an app off that the user turned off there.
	app.RefuseLaunchAtLogin = true
	app.Press(toggle)
	app.WaitFor("text:Your system keeps this off. Turn Kaji on in the system's login items.", 3*time.Second)
	expect(false)
	app.Screenshot("settings/launch-at-login-refused")
	app.RefuseLaunchAtLogin = false
	app.Press(toggle)
	expect(true)
	app.WaitForGone("text:Your system keeps this off. Turn Kaji on in the system's login items.", 3*time.Second)
	app.Press(toggle)
	expect(false)
	if app.LaunchAtLogin {
		t.Fatal("the switch is off and the system still starts Kaji at login")
	}
}
