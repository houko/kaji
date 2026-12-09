//go:build !js

package main

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/packages/protocol"
)

// openAutomationsTab goes to Automations from the sidebar and shows its tab ("schedules" or "workflows").
func openAutomationsTab(app *nsgotest.App, tab string) {
	app.Press("id:nav-automations")
	app.WaitFor("id:automations-surface", 3*time.Second)
	app.Press("id:automations-tab-" + tab)
	app.WaitFor("id:screen-"+tab, 3*time.Second)
}

// openUsage opens the Usage dialog from the sidebar's usage bar.
func openUsage(app *nsgotest.App) {
	leaveSettings(app)
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal >> id:screen-usage", 3*time.Second)
}

// resumeSessionFromPalette opens the Import Session dialog through the command center's Resume session row.
func resumeSessionFromPalette(app *nsgotest.App) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Resume session")
	app.WaitFor("id:command-center-palette >> role:option >> text:Resume session", 3*time.Second)
	app.Key("enter")
	app.WaitFor("id:import-session-dialog", 3*time.Second)
}

// TestKajiNavConsolidation covers the merged destinations: a saved Schedules destination lands on Automations' Schedules tab and Workflows is its other tab; Projects' Cleanup tab, which Fleet links to, lists worktrees to clean up and its Archived tab restores an archived workspace; Fleet's counters open Home on one section; Usage is a dialog that Escape closes back onto the workspace; the command center's Resume session opens the Import Session dialog; and a schedule bound to a workspace shows as ⏱1 in its header, which pauses it and opens Automations.
func TestKajiNavConsolidation(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1280, 820, map[string]string{
		"kaji.activeNav": `{"version":0,"value":"schedules"}`,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// 1. A destination saved as Schedules lands on Automations with the Schedules tab selected.
	app.WaitFor("id:automations-surface >> id:screen-schedules", 5*time.Second)
	app.WaitFor("id:automations-tab-schedules", 3*time.Second)
	for _, gone := range []string{"nav-schedules", "nav-workflows", "nav-sessions"} {
		if app.Exists("id:" + gone) {
			t.Fatalf("the sidebar still has %s", gone)
		}
	}
	app.WaitFor("id:nav-automations", 3*time.Second)
	app.Settle()
	app.Screenshot("nav/after-sidebar-items")
	app.Screenshot("automations/after")

	// 2. Workflows is Automations' other tab, with its actions on the tab row.
	openAutomationsTab(app, "workflows")
	app.WaitFor("id:automations-surface >> id:workflow-new-btn", 3*time.Second)
	if app.Exists("id:screen-schedules") {
		t.Fatal("the Schedules tab still shows on Workflows")
	}

	// 3. Fleet links to Projects' Cleanup tab, which lists the worktree workspaces to clean up.
	wt, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "cleanup-candidate", CreateWorktree: true})
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	if app.Exists("id:fleet-tab-cleanup") {
		t.Fatal("Fleet still has a Cleanup tab")
	}
	app.Press("id:fleet-open-cleanup")
	app.WaitFor("id:screen-projects >> id:fleet-cleanup", 3*time.Second)
	app.WaitFor("id:cleanup-row-"+wt.Workspace.ID, 15*time.Second)
	app.Settle()
	app.Screenshot("projects/after-cleanup")

	// 4. Archived lists the workspaces the sidebar shows under Show archived, and restores one in place.
	gone, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "archived-spike"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.ArchiveWorkspace(ctx, gone.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}
	app.Press("id:projects-tab-archived")
	app.WaitFor("id:projects-archived-"+gone.Workspace.ID+" >> text:archived-spike", 5*time.Second)
	app.Press("id:projects-archived-restore-" + gone.Workspace.ID)
	app.WaitForGone("id:projects-archived-"+gone.Workspace.ID, 5*time.Second)

	// 5. Fleet's Running counter opens Home on Working alone, which the chip clears.
	app.Press("id:nav-fleet")
	app.Press("id:fleet-kpi-running")
	app.WaitFor("id:home-surface >> id:home-filter", 3*time.Second)
	app.WaitFor("id:home-section-working", 3*time.Second)
	if app.Exists("id:home-section-needs") {
		t.Fatal("the filtered list still shows Needs you")
	}
	app.Press("id:home-filter-clear")
	app.WaitForGone("id:home-filter", 3*time.Second)
	app.WaitFor("id:home-section-needs", 3*time.Second)

	// 6. Usage opens as a dialog over the workspace, and Escape closes it back onto that workspace.
	demo := &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "nightly-deps", InitialAgent: demo})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	openUsage(app)
	app.WaitFor("id:usage-tabs", 3*time.Second)
	app.Settle()
	app.Screenshot("usage/after-modal")
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)
	app.WaitFor("id:workspace-surface >> id:ws-breadcrumbs >> text:nightly-deps", 3*time.Second)

	// 7. The command center's Resume session opens the Import Session dialog, where the Sessions screen went.
	resumeSessionFromPalette(app)
	app.WaitFor("id:import-session-refresh", 3*time.Second)
	app.Press("id:import-session-close")
	app.WaitForGone("id:import-session-dialog", 3*time.Second)

	// 8. A schedule bound to the workspace shows as ⏱1 in its header; its popover pauses it and opens Automations.
	if app.Exists("id:ws-automations") {
		t.Fatal("the header shows automations before any is bound")
	}
	sc, err := cl.CreateSchedule(ctx, protocol.Schedule{Name: "nightly-deps", Cron: "0 3 * * *", WorkspaceID: ws.Workspace.ID, Cwd: ws.Workspace.Cwd, Provider: "demo", Prompt: "Update dependencies"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:ws-header >> id:ws-automations >> text:1", 5*time.Second)
	app.Press("id:ws-automations")
	app.WaitFor("id:ws-automation-"+sc.ID+" >> text:nightly-deps", 3*time.Second)
	app.WaitFor("id:ws-automation-"+sc.ID+" >> text:/^Next /", 3*time.Second)
	app.Settle()
	app.Screenshot("ws-header/after-automations")
	app.Press("id:ws-automation-pause-" + sc.ID)
	app.WaitFor("id:ws-automation-"+sc.ID+" >> text:Paused", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListSchedules(ctx)
		return err == nil && len(list) == 1 && list[0].Paused
	})
	app.Press("id:ws-automations-open")
	app.WaitFor("id:automations-surface >> id:screen-schedules", 3*time.Second)
	app.WaitFor("id:schedule-card-"+sc.ID, 3*time.Second)
}
