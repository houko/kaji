//go:build !js

package fixture

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// mobileSettings are the pages the compact layout pushes over its tabs for Settings: its list and the pages the list opens.
var mobileSettings = []string{"id:more-surface", "id:screen-settings", "id:screen-projects", "id:screen-fleet", "id:automations-surface"}

func settingsShown(app *nsgotest.App) bool {
	return !app.Exists("id:tab-bar") && slices.ContainsFunc(mobileSettings, app.Exists)
}

// TabSelected fails the test unless the tab bar selects tab or, for tab-settings, Settings fills the phone without the bar.
func TabSelected(t *testing.T, app *nsgotest.App, tab string) {
	t.Helper()
	app.WaitUntil(3*time.Second, func() bool {
		if tab == "tab-settings" {
			return settingsShown(app)
		}
		return app.Exists(MobileTabSelector(tab)) && app.Find(MobileTabSelector(tab)).Props.Selected
	})
}

// MobileTabSelector names a tab of the phone's tab bar: tab-control, tab-spaces, tab-team or tab-hosts.
func MobileTabSelector(tab string) string { return "id:tab-bar >> id:" + tab }

// PressCompose presses the phone's compose key, which takes input once the host has answered.
func PressCompose(app *nsgotest.App) {
	app.WaitUntil(20*time.Second, func() bool { return app.Enabled("id:compose-key") })
	app.Press("id:compose-key")
}

// PressMobileTab shows a root page of the phone: a tab of its bar or, for tab-settings, the list the portrait in a tab's header opens. A pushed page covers the bar, so back leaves it first.
func PressMobileTab(app *nsgotest.App, tab string) {
	if tab == "tab-settings" {
		// A page a tab pushed over its root, such as the orders, has no portrait.
		upUntil(app, func() bool { return app.Exists("id:more-surface") || app.Exists("id:open-settings") })
		if !app.Exists("id:more-surface") {
			// The tabs' pages stay mounted while they are hidden, each with its own portrait; only the shown one matches.
			app.Press("id:open-settings")
			app.WaitFor("id:more-surface", 3*time.Second)
		}
		return
	}
	upUntil(app, func() bool { return app.Exists(MobileTabSelector(tab)) })
	app.Press(MobileTabSelector(tab))
}

// upUntil goes back until shown. The page still loads as an app starts, and back closes a toast or a menu before it leaves a page, so it waits between steps.
func upUntil(app *nsgotest.App, shown func() bool) {
	if !settingsShown(app) && !app.Exists("id:tab-bar") {
		app.WaitUntil(6*time.Second, func() bool { return shown() || settingsShown(app) || app.Exists("id:tab-bar") })
	}
	for range 5 {
		if shown() {
			return
		}
		app.Back()
		app.Settle()
	}
	app.WaitUntil(3*time.Second, shown)
}

// StartPhoneDemo opens the demo workspace from the empty Spaces page.
func StartPhoneDemo(app *nsgotest.App) {
	PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-empty-demo", 8*time.Second)
	app.Press("id:sidebar-empty-demo")
}
