//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// SettingsHidesTheSidebar opens Settings from Fleet: Settings takes the whole window, its own list of sections in the sidebar's place, and its header's back button returns to Fleet with the sidebar.
func SettingsHidesTheSidebar(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-page-appearance", 3*time.Second)
	app.WaitForGone("id:sidebar-list", 3*time.Second)
	if app.Exists("id:btn-toggle-sidebar") {
		t.Fatal("Settings offers to toggle a sidebar it does not show")
	}
	app.Settle()
	app.Screenshot("settings-sidebar/settings")

	app.Press("id:btn-settings-back")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.WaitFor("id:sidebar-list", 3*time.Second)
	app.WaitForGone("id:screen-settings", 3*time.Second)
}
