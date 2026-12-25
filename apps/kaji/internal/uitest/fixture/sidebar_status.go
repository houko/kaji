//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// LeaveSettings goes back from Settings, which shows no sidebar, so a step after it can reach the sidebar; anywhere else it does nothing.
func LeaveSettings(app *nsgotest.App) {
	if app.Exists("id:btn-settings-back") {
		app.Press("id:btn-settings-back")
		app.WaitForGone("id:screen-settings", 3*time.Second)
	}
}

// OpenFromMore picks item from the sidebar footer's More menu.
func OpenFromMore(app *nsgotest.App, item string) {
	LeaveSettings(app)
	app.Press("id:nav-more")
	app.WaitFor("id:"+item, 3*time.Second)
	app.Press("id:" + item)
}

// RunPaletteCommand picks the command center's row labelled label.
func RunPaletteCommand(app *nsgotest.App, label string) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", label)
	option := "id:command-center-palette >> role:option >> text:" + label
	app.WaitFor(option, 3*time.Second)
	app.Press(option)
	app.WaitForGone("id:command-center-palette", 3*time.Second)
}

// OpenNotices opens the sidebar's notices, unless they are open, until notice shows among them.
func OpenNotices(app *nsgotest.App, notice string) {
	LeaveSettings(app)
	app.WaitFor("id:sidebar-notices", 10*time.Second)
	if !app.Exists("id:" + notice) {
		app.Press("id:sidebar-notices")
	}
	app.WaitFor("id:"+notice, 10*time.Second)
}

// SidebarOption picks an entry of the list's ⋯ options, through the submenus path names first.
func SidebarOption(app *nsgotest.App, path ...string) {
	app.Press("id:sidebar-options")
	for _, id := range path {
		app.WaitFor("id:"+id, 3*time.Second)
		app.Press("id:" + id)
	}
}

// RevealRow expands the sidebar's collapsed status groups (Working, Snoozed and Done start collapsed) until workspace wsID's row shows and stays: a row can still move to another group as the daemon's last update arrives.
func RevealRow(app *nsgotest.App, wsID string) {
	LeaveSettings(app)
	row := "id:ws-row-" + wsID
	deadline := time.Now().Add(5 * time.Second)
	delay := defaultPollInitial
	for seen := 0; seen < 3; {
		if time.Now().After(deadline) {
			app.WaitFor(row, time.Millisecond)
			return
		}
		for _, g := range []string{state.InboxWorking, state.InboxSnoozed, state.InboxDone} {
			// A collapsed group holds its header alone.
			if nodes := app.Query("id:sidebar-group-inbox:" + g); len(nodes) > 0 && len(nodes[0].Children) == 1 {
				app.Press("id:sidebar-section-inbox:" + g)
			}
		}
		app.Settle()
		if app.Exists(row) {
			seen++
			if seen >= 3 {
				return
			}
			time.Sleep(15 * time.Millisecond)
		} else {
			seen = 0
			time.Sleep(delay)
			delay = NextPollDelay(delay, defaultPollMax)
		}
	}
}

// OpenNewWorkspaceDialog opens the New Workspace dialog from Home's project menu, where the sidebar's + goes. Before there is a project the sidebar's + opens the dialog itself (state.HomeState.Show), at once or once the host's lists arrive, over Home's welcome: a press on the welcome's Add project would land on the dialog's backdrop under -target and close it again.
func OpenNewWorkspaceDialog(app *nsgotest.App) {
	LeaveSettings(app)
	app.Press("id:sidebar-new")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:new-workspace-dialog") || app.Exists("id:home-project") })
	if !app.Exists("id:new-workspace-dialog") {
		app.Press("id:home-project")
		app.WaitFor("id:home-project-other", 3*time.Second)
		app.Press("id:home-project-other")
	}
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
}
