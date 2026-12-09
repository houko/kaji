//go:build !js

package main

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// leaveSettings goes back from Settings, which shows no sidebar, so a step after it can reach the sidebar; anywhere else it does nothing.
func leaveSettings(app *nsgotest.App) {
	if app.Exists("id:btn-settings-back") {
		app.Press("id:btn-settings-back")
		app.WaitForGone("id:screen-settings", 3*time.Second)
	}
}

// openFromMore picks item from the sidebar footer's More menu.
func openFromMore(app *nsgotest.App, item string) {
	leaveSettings(app)
	app.Press("id:nav-more")
	app.WaitFor("id:"+item, 3*time.Second)
	app.Press("id:" + item)
}

// runPaletteCommand picks the command center's row labelled label.
func runPaletteCommand(app *nsgotest.App, label string) {
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", label)
	option := "id:command-center-palette >> role:option >> text:" + label
	app.WaitFor(option, 3*time.Second)
	app.Press(option)
	app.WaitForGone("id:command-center-palette", 3*time.Second)
}

// openNotices opens the sidebar's notices, unless they are open, until notice shows among them.
func openNotices(app *nsgotest.App, notice string) {
	leaveSettings(app)
	app.WaitFor("id:sidebar-notices", 10*time.Second)
	if !app.Exists("id:" + notice) {
		app.Press("id:sidebar-notices")
	}
	app.WaitFor("id:"+notice, 10*time.Second)
}

// sidebarOption picks an entry of the list's ⋯ options, through the submenus path names first.
func sidebarOption(app *nsgotest.App, path ...string) {
	app.Press("id:sidebar-options")
	for _, id := range path {
		app.WaitFor("id:"+id, 3*time.Second)
		app.Press("id:" + id)
	}
}

// TestKajiSidebarStatus covers the sidebar as one list grouped by status: a header of search and + alone, rows under Needs you, Ready and Working in that order, the row numbers and the held layout while mod is down, mod+2 opening the second row, the list's keys completing a row that mod+z brings back, grouping by project from ⋯, the footer's destinations and the usage bar.
func TestKajiSidebarStatus(t *testing.T) {
	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	workspace := func(id string) protocol.Workspace {
		list, err := f.cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.ID == id {
				return w
			}
		}
		t.Fatalf("workspace %s not found", id)
		return protocol.Workspace{}
	}

	// 1. The header holds the search box, with the list's options at its end, and + alone: no mode toggle, Arena, Command Center or group button.
	app.WaitFor("id:sidebar-search", 3*time.Second)
	app.WaitFor("id:sidebar-new", 3*time.Second)
	for _, gone := range []string{"btn-sidebar-inbox", "btn-command-center", "btn-sidebar-arena", "btn-sidebar-group", "btn-new-workspace", "btn-toggle-archived", "btn-sidebar-active-first", "btn-manage-labels", "sidebar-filter"} {
		if app.Exists("id:" + gone) {
			t.Fatalf("the sidebar still shows %s", gone)
		}
	}
	for _, b := range app.Query("id:sidebar-header >> role:button") {
		if !slices.Contains([]string{"Search", "Group and filter", "New workspace"}, b.Props.Label) {
			t.Fatalf("the sidebar header has a button %q", b.Props.Label)
		}
	}
	app.Press("id:sidebar-search")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.Press("id:sidebar-new")
	app.WaitUntil(3*time.Second, func() bool {
		return app.Exists("id:home-dispatch-input") && app.Find("id:home-dispatch-input").Focused
	})

	// 2. A permission request, an unread finish and a running agent land under Needs you, Ready and Working, in that order; Working starts collapsed.
	if _, err := f.cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: f.askingAgent, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool { return len(agentAttention(t, f.cl, f.askingAgent).PendingPermissions) == 1 })
	busy, err := f.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: f.dir, Title: "Migrate storage", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "hello, hang forever"})
	if err != nil || busy.Agent == nil {
		t.Fatalf("create the working workspace: %v", err)
	}
	app.WaitFor("id:sidebar-group-inbox:needs >> id:ws-row-"+f.asking, 8*time.Second)
	app.WaitFor("id:sidebar-group-inbox:ready >> id:ws-row-"+f.ready, 3*time.Second)
	app.WaitFor("id:sidebar-section-inbox:working", 8*time.Second)
	if app.Exists("id:ws-row-" + busy.Workspace.ID) {
		t.Fatal("Working is not collapsed by default")
	}
	y := func(key string) core.Points { return app.Find("id:sidebar-group-" + key).Frame.Origin.Y }
	if !(y("inbox:needs") < y("inbox:ready") && y("inbox:ready") < y("inbox:working")) {
		t.Fatalf("groups out of order: needs %v, ready %v, working %v", y("inbox:needs"), y("inbox:ready"), y("inbox:working"))
	}
	app.Press("id:sidebar-section-inbox:working")
	app.WaitFor("id:sidebar-group-inbox:working >> id:ws-row-"+busy.Workspace.ID, 3*time.Second)
	app.Press("id:ws-row-" + f.ready)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Press("id:tab-diff")
	app.HoverOut()
	app.Settle()
	app.Screenshot("sidebar/after")

	// 3. Holding mod numbers the first rows and holds the list still: a read row whose agent starts working meanwhile keeps its place until mod is let go.
	order := f.sidebarOrder()
	app.KeyDown("mod")
	app.WaitFor("id:ws-row-hint-1", 3*time.Second)
	app.WaitFor("id:ws-row-"+order[0]+" >> id:ws-row-hint-1", 3*time.Second)
	app.Settle()
	app.Screenshot("sidebar/after-mod-hints")
	idleAgents, err := f.cl.ListAgents(ctx, f.idle, false)
	if err != nil || len(idleAgents) == 0 {
		t.Fatalf("list the idle workspace's agents: %v", err)
	}
	if _, err := f.cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: idleAgents[0].ID, Text: "hello, hang forever"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(8*time.Second, func() bool {
		ag, err := f.cl.GetAgent(ctx, idleAgents[0].ID)
		return err == nil && ag.Status == protocol.AgentStatusRunning
	})
	app.Settle()
	if got := f.sidebarOrder(); !slices.Equal(got, order) {
		t.Fatalf("rows moved while mod was held: %v, was %v", got, order)
	}
	app.KeyUp("mod")
	app.WaitForGone("id:ws-row-hint-1", 3*time.Second)
	app.WaitFor("id:sidebar-group-inbox:working >> id:ws-row-"+f.idle, 5*time.Second)

	// 4. mod+2 opens the second row where it waits.
	app.Press("id:nav-home")
	app.WaitFor("id:home-surface", 3*time.Second)
	order = f.sidebarOrder()
	app.Key("mod+2")
	app.WaitUntil(5*time.Second, func() bool {
		var nav state.NavSection
		var sel string
		app.Post(func() {
			nav = f.st.ActiveNav.GetUntracked()
			sel = f.st.SelectedWorkspaceID.GetUntracked()
		})
		app.Settle()
		return nav == state.NavWorkspace && sel == order[1]
	})

	// 5. With the keyboard focus in the list, the cursor starts on the open workspace's row: j moves to the next and e completes it; mod+z brings it back.
	order = f.sidebarOrder()
	app.Press("id:ws-row-" + order[0])
	app.WaitFor("id:workspace-surface", 3*time.Second)
	target := order[1]
	app.Focus("id:sidebar-list")
	app.Key("j")
	app.Key("e")
	app.WaitUntil(5*time.Second, func() bool { return workspace(target).Archived })
	app.Key("mod+z")
	app.WaitUntil(5*time.Second, func() bool { return !workspace(target).Archived })

	// 6. Grouping by project from ⋯ regroups the list, and grouping by status brings the groups back.
	sidebarOption(app, "sidebar-group-project")
	app.WaitFor("id:sidebar-section-project:"+workspace(f.ready).ProjectID, 3*time.Second)
	app.WaitForGone("id:sidebar-group-inbox:needs", 3*time.Second)
	sidebarOption(app, "sidebar-group-status")
	app.WaitFor("id:sidebar-group-inbox:needs", 3*time.Second)

	// 7. The footer's destinations open their screens.
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Press("id:nav-automations")
	app.WaitFor("id:automations-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)

	// 8. The usage bar opens Usage.
	openUsage(app)
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)
}

// TestKajiSidebarFooterNarrow renders the sidebar narrower than its desktop width: the footer's destinations show their icons alone, still named for assistive technology, with a tooltip that names them with their key.
func TestKajiSidebarFooterNarrow(t *testing.T) {
	// Keep the host's own provider usage out of the usage bar.
	t.Setenv("HOME", t.TempDir())
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	dir, err := os.MkdirTemp("/tmp", "sidebar-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release notes", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "Summarize the open work"})
	if err != nil || res.Agent == nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 15000); err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: "light"})
		return core.View{
			Style: core.Style{Width: core.Pt(200), Height: core.Pct(100)},
			// A sidebar with OnDismiss is the compact screens' sheet, whose rows are not dragged to a split.
			Children: []core.Node{sidebar.View{App: st, OnDismiss: func() {}}},
		}
	}, nsgotest.Size(200, 640), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), englishStorage(nil))
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	// The notices bell shows while the host holds its computer awake.
	app.Post(func() {
		st.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeAgent, Supported: true, Active: true})
	})
	app.WaitFor("id:sidebar-notices", 3*time.Second)
	for id, name := range map[string]string{"nav-fleet": "Agent Fleet", "nav-automations": "Automations", "nav-settings": "Settings", "nav-more": "More", "sidebar-notices": "Notices"} {
		if got := app.Find("id:" + id).Props.Label; got != name {
			t.Fatalf("%s is named %q, want %q", id, got, name)
		}
		if app.Exists("id:" + id + " >> text:" + name) {
			t.Fatalf("%s shows its name at a narrow width", id)
		}
	}
	app.Settle()
	app.Screenshot("sidebar/after-footer-narrow")
	// Under -target macos a synthesized hover does not open a tooltip, so only headless runs check its text.
	if headless() {
		app.Hover("id:nav-fleet")
		app.WaitFor("id:nav-fleet-tip", 3*time.Second)
		app.WaitFor(`text:/^Agent Fleet \(.+0\)$/`, 3*time.Second)
		// The icon-only More and notices bell are named on hover too, and their tips step aside while their popups are open.
		for _, c := range []struct{ id, name, item string }{{"nav-more", "More", "nav-projects"}, {"sidebar-notices", "Notices", "sidebar-keep-awake"}} {
			app.Hover("id:" + c.id)
			app.WaitFor("text:/^"+c.name+"$/", 3*time.Second)
			app.Press("id:" + c.id)
			app.WaitFor("id:"+c.item, 3*time.Second)
			app.WaitForGone("text:/^"+c.name+"$/", 3*time.Second)
			app.Key("escape")
			app.WaitForGone("id:"+c.item, 3*time.Second)
		}
	}
	// The keyboard's focus names them at once, on every target.
	for _, c := range []struct{ id, name string }{{"nav-more", "More"}, {"sidebar-notices", "Notices"}} {
		app.Focus("id:" + c.id)
		app.Settle()
		app.Screenshot("sidebar/after-footer-" + c.id + "-tip")
		app.WaitFor("text:/^"+c.name+"$/", 3*time.Second)
	}
	// A tip the keyboard's focus showed stays hidden once the trigger's menu opens and an item takes the focus elsewhere, so it does not come back over the trigger when the menu closes.
	app.Focus("id:nav-more")
	app.WaitFor("text:/^More$/", 3*time.Second)
	app.Key("enter")
	app.WaitFor("id:nav-more-add-host", 3*time.Second)
	app.WaitForGone("text:/^More$/", 3*time.Second)
	app.Press("id:nav-more-add-host")
	app.WaitForGone("id:nav-more-add-host", 3*time.Second)
	app.Settle()
	if !app.Find("id:nav-more").Focused && app.Exists("text:/^More$/") {
		t.Fatal("More's tip shows again after an item of its menu took the focus away")
	}
}

// TestKajiSidebarModeMigration covers the move from the two sidebar modes to the one list: a user of the inbox lands on the status grouping with nothing to answer, while a user of the workspace list is offered grouping by project once, which takes effect when accepted and does not come back.
func TestKajiSidebarModeMigration(t *testing.T) {
	start := func(t *testing.T, storage map[string]string) (*nsgotest.App, protocol.Workspace) {
		t.Helper()
		app, cl, repo := startHomeTestApp(t, 1280, 820, storage)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Release notes"})
		if err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:sidebar-group-inbox:drafts >> id:ws-row-"+res.Workspace.ID, 5*time.Second)
		return app, res.Workspace
	}
	t.Run("inbox", func(t *testing.T) {
		app, _ := start(t, map[string]string{"kaji.sidebarMode": `{"version":0,"value":"inbox"}`})
		app.Settle()
		if app.Exists("id:sidebar-project-hint") {
			t.Fatal("an inbox user was offered grouping by project")
		}
	})
	t.Run("list", func(t *testing.T) {
		app, ws := start(t, map[string]string{
			"kaji.sidebarMode":      `{"version":0,"value":"list"}`,
			"kaji.sidebarGroupMode": `{"version":0,"value":"project"}`,
		})
		app.WaitFor("id:sidebar-project-hint", 3*time.Second)
		app.Settle()
		app.Screenshot("sidebar/after-project-hint")
		app.Press("id:sidebar-project-hint-apply")
		app.WaitForGone("id:sidebar-project-hint", 3*time.Second)
		app.WaitFor("id:sidebar-group-project:"+ws.ProjectID+" >> id:ws-row-"+ws.ID, 3*time.Second)
		sidebarOption(app, "sidebar-group-status")
		app.WaitFor("id:sidebar-group-inbox:drafts", 3*time.Second)
		if app.Exists("id:sidebar-project-hint") {
			t.Fatal("the offer came back after it was answered")
		}
	})
}

// revealRow expands the sidebar's collapsed status groups (Working, Snoozed and Done start collapsed) until workspace wsID's row shows and stays: a row can still move to another group as the daemon's last update arrives.
func revealRow(app *nsgotest.App, wsID string) {
	leaveSettings(app)
	row := "id:ws-row-" + wsID
	deadline := time.Now().Add(5 * time.Second)
	for seen := 0; seen < 3; {
		if time.Now().After(deadline) {
			app.WaitFor(row, time.Millisecond)
			return
		}
		for _, g := range []string{state.InboxWorking, state.InboxSnoozed, state.InboxDone} {
			// A collapsed group holds its header alone.
			if grp := "id:sidebar-group-inbox:" + g; app.Exists(grp) && len(app.Find(grp).Children) == 1 {
				app.Press("id:sidebar-section-inbox:" + g)
			}
		}
		app.Settle()
		if app.Exists(row) {
			seen++
		} else {
			seen = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// openNewWorkspaceDialog opens the New Workspace dialog from Home's project menu, where the sidebar's + goes, or from Home's welcome before there is a project.
func openNewWorkspaceDialog(app *nsgotest.App) {
	leaveSettings(app)
	app.Press("id:sidebar-new")
	app.WaitFor("id:home-surface", 3*time.Second)
	if app.Exists("id:welcome-open-project") {
		app.Press("id:welcome-open-project")
	} else {
		app.Press("id:home-project")
		app.WaitFor("id:home-project-other", 3*time.Second)
		app.Press("id:home-project-other")
	}
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
}
