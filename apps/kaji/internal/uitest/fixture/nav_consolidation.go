//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// OpenAutomationsTab goes to Automations from the sidebar and shows its tab ("schedules" or "workflows").
func OpenAutomationsTab(app *nsgotest.App, tab string) {
	app.Press("id:nav-automations")
	app.WaitFor("id:automations-surface", 3*time.Second)
	app.Press("id:automations-tab-" + tab)
	app.WaitFor("id:screen-"+tab, 3*time.Second)
}

// OpenUsage opens the Usage dialog from the sidebar's usage bar.
func OpenUsage(app *nsgotest.App) {
	LeaveSettings(app)
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal >> id:screen-usage", 3*time.Second)
}

// ResumeSessionFromPalette opens the Import Session dialog through the command center's Resume session row.
func ResumeSessionFromPalette(app *nsgotest.App) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Resume session")
	app.WaitFor("id:command-center-palette >> role:option >> text:Resume session", 3*time.Second)
	app.Key("enter")
	app.WaitFor("id:import-session-dialog", 3*time.Second)
}
