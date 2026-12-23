//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// KeymapMigrationWhatsNew: a client that ran a version before the new keys, on a host whose company is set up, opens on What's New with the old keys beside the new ones, even with no newer release notes; its switch puts the panes back on mod+1..7, and the comparison shows only once.
func KeymapMigrationWhatsNew(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, fixture.FocusingViews(), fixture.EnglishStorage(map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     `{"version":0,"value":"` + changelog.Latest() + `"}`,
	}))

	// 1. The comparison opens at the top of What's New: the panes' row, the workspace jumps, Home on Bots' key and a new action.
	app.WaitFor("id:changelog-dialog >> id:whats-new-keys", 5*time.Second)
	for _, row := range []string{state.FamilyPanes, state.FamilyJumps, "nav.home", "ship.primary"} {
		app.WaitFor("id:whats-new-keys >> id:whats-new-keys-"+row, 3*time.Second)
	}
	app.WaitFor("id:whats-new-keys-nav.home >> text:Home (was Bots)", 3*time.Second)
	app.Settle()
	app.Screenshot("keymap/after-whats-new")

	// 2. Keeping the previous keys puts Review back on mod+4.
	app.Press("id:whats-new-keep-legacy")
	app.Settle()
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:pane-chat", 5*time.Second)
	app.Key("mod+4")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Key("mod+1")
	app.WaitFor("id:pane-chat", 3*time.Second)

	// The comparison was shown once: What's New opened again lists the releases alone.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "changelog")
	app.Key("enter")
	app.WaitFor("id:changelog-dialog", 3*time.Second)
	app.WaitFor("id:changelog-release-"+changelog.Latest(), 3*time.Second)
	if app.Exists("id:whats-new-keys") {
		t.Fatal("What's New compared the keys again after it had shown them")
	}
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)
}

// KeymapMigrationNewUser: a client with no earlier version starts on onboarding and the new keys, and never sees the comparison.
func KeymapMigrationNewUser(t *testing.T) {
	app := fixture.StartShellTestApp(t, state.BootOptions{}, fixture.FocusingViews())
	app.WaitFor("id:onboarding-dialog", 5*time.Second)
	if app.Exists("id:whats-new-keys") || app.Exists("id:changelog-dialog") {
		t.Fatal("a new user saw What's New over onboarding")
	}
	walkOnboarding(app)
	app.Settle()
	if app.Exists("id:whats-new-keys") || app.Exists("id:changelog-dialog") {
		t.Fatal("a new user saw the key comparison after onboarding")
	}
}

// KeymapMigrationNotOnPhones: a phone that ran a version before the new keys, on a host whose company is set up, opens What's New on a newer release's notes alone, with no comparison of keys it has no keyboard for.
func KeymapMigrationNotOnPhones(t *testing.T) {
	switch nsgotest.Target() {
	case "macos", "windows", "linux", "web":
		t.Skip("a desktop target keeps its own idiom over nsgotest.Idiom, where the comparison belongs")
	}
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(map[string]string{
		"kaji.onboardingCompleted": `{"version":0,"value":true}`,
		"kaji.lastSeenRelease":     `{"version":0,"value":"0.0.1"}`,
	}))
	app.WaitFor("id:changelog-dialog >> id:changelog-release-"+changelog.Latest(), 5*time.Second)
	app.Settle()
	if app.Exists("id:whats-new-keys") {
		t.Fatal("What's New compared the keyboard shortcuts on a phone")
	}
	app.Screenshot("keymap/phone-whats-new")
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)
}
