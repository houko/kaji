//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// startMobileShellApp starts a daemon that lists a git project, then the app on a 390×844 phone, and returns the app, a client of the daemon and the project's folder.
func startMobileShellApp(t *testing.T) (*nsgotest.App, *client.Client, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := filepath.Join(t.TempDir(), "mobile-share")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# mobile share\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "add", "-A")
	runGitT(t, repo, "commit", "-m", "initial")
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), englishStorage(nil))
	return app, cl, repo
}

// tabSelected fails the test unless the tab bar selects tab.
func tabSelected(t *testing.T, app *nsgotest.App, tab string) {
	t.Helper()
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:" + tab).Props.Selected })
}

// TestKajiMobileShell covers the phone layout: it lands on Home with the tab bar; a permission is approved on its Home row without leaving Home; More lists every destination and host action by name, opens Fleet in its place and comes back; a workspace covers the tab bar and back returns to the page it was opened from without stopping its agent; a row's long press offers Done and Snooze; the diff stat opens Review as a full-screen sheet that keeps the attention slot; and Ship shows over the composer while the agent is idle with changes to deliver.
func TestKajiMobileShell(t *testing.T) {
	app, cl, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	demo := &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}
	create := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialAgent: demo, InitialPrompt: prompt})
		if err != nil || res.Agent == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		return res
	}
	pending := func(agentID string) int { return len(agentAttention(t, cl, agentID).PendingPermissions) }

	// 1. The app lands on Home with the tab bar, Home selected.
	app.WaitFor("id:home-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	tabSelected(t, app, "tab-home")

	// 2. A permission and a question wait on Home; Approve on the permission's row answers it in place.
	build := create("fix-auth-401", "Run shell verification with permission")
	ask := create("api-pagination", "Ask a question about storage")
	app.WaitUntil(10*time.Second, func() bool { return pending(build.Agent.ID) == 1 })
	app.WaitFor("id:home-approve-"+build.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-option-"+ask.Workspace.ID+"-1", 5*time.Second)
	app.WaitFor("id:tab-home-badge", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile/after-home")
	app.Press("id:home-approve-" + build.Workspace.ID)
	app.WaitUntil(8*time.Second, func() bool { return pending(build.Agent.ID) == 0 })
	if !app.Exists("id:home-surface") || app.Exists("id:workspace-surface") {
		t.Fatal("approving on the row left Home")
	}

	// 3. More lists every destination and host action by name; Fleet opens in its place and back returns to the list, then Home.
	app.Press("id:tab-more")
	app.WaitFor("id:more-surface", 3*time.Second)
	tabSelected(t, app, "tab-more")
	for _, item := range []string{"Agent Fleet", "Automations", "Projects", "Usage", "Settings", "Pair device", "Add host"} {
		app.WaitFor("id:more-list >> text:"+item, 3*time.Second)
	}
	app.Screenshot("mobile/after-more")
	app.Press("id:more-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	tabSelected(t, app, "tab-more")
	// Back closes a toast first, as it does any layer over the page.
	expireToasts(app)
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	tabSelected(t, app, "tab-home")

	// 4. A workspace opened from Home covers the tab bar; back returns to Home and its agent keeps running.
	hang := create("nightly-build", "Tail the build log and hang forever")
	app.WaitFor("id:home-section-working", 8*time.Second)
	app.Press("id:home-section-toggle-working")
	app.WaitFor("id:home-select-"+hang.Workspace.ID, 5*time.Second)
	app.Press("id:home-select-" + hang.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tabbar", 3*time.Second)
	app.WaitFor("id:agent-composer >> text:Stop", 5*time.Second)
	expireToasts(app)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	tabSelected(t, app, "tab-home")
	agentKeepsRunning(t, cl, hang.Agent.ID, "back")

	// 5. A row's long press, or a secondary click, offers Done and Snooze.
	row := "id:home-row-" + hang.Workspace.ID
	if headless() {
		app.LongPress(row)
	} else {
		app.RightClick(row)
	}
	app.WaitFor("id:home-menu-done-"+hang.Workspace.ID, 3*time.Second)
	app.WaitFor("id:home-menu-snooze-"+hang.Workspace.ID, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:home-menu-done-"+hang.Workspace.ID, 3*time.Second)

	// 6. With changes in the checkout and the agent idle, the workspace shows its diff stat and Ship over the composer.
	if _, err := cl.WaitForFinish(ctx, build.Agent.ID, 15000); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# mobile share\n\nShare sheets from the phone.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	tabSelected(t, app, "tab-spaces")
	revealRow(app, build.Workspace.ID)
	app.Press("id:ws-row-" + build.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitFor("id:ws-mobile-review", 10*time.Second)
	app.WaitFor("id:ship-action >> id:ship-primary", 5*time.Second)
	app.Settle()
	app.Screenshot("mobile/after-ship")

	// 7. The diff stat opens Review as a full-screen sheet; a permission that comes while it shows takes the attention slot at its foot.
	app.Press("id:ws-mobile-review")
	app.WaitFor("id:pane-sheet", 3*time.Second)
	app.WaitFor("id:pane-sheet >> id:pane-diff", 5*time.Second)
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: build.Agent.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return pending(build.Agent.ID) == 1 })
	app.WaitFor("id:pane-sheet >> id:attention-slot >> id:permission-card", 8*time.Second)
	if n := len(app.Query("id:attention-slot")); n != 1 {
		t.Fatalf("%d attention slots show, want the sheet's alone", n)
	}
	app.Settle()
	app.Screenshot("mobile/after-workspace-approval")

	// Closing the sheet returns to the chat, the slot back over the composer; back returns to Spaces, where the workspace was opened.
	app.Press("id:pane-sheet-close")
	app.WaitForGone("id:pane-sheet", 3*time.Second)
	app.WaitFor("id:attention-slot >> id:permission-card", 3*time.Second)
	// The permission's notification stays until it is answered or closed, and back closes it first, as it does any layer over the page.
	if toast := "id:agent:" + build.Agent.ID + "-close"; app.Exists(toast) {
		app.Press(toast)
		app.WaitForGone(toast, 3*time.Second)
	}
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	tabSelected(t, app, "tab-spaces")
}

// TestKajiMobileDispatchSheet covers the tab bar's ＋: it opens Home's dispatch bar in a sheet over the page that shows, More or Spaces, and dispatching a task closes it and the page on the new workspace, which back leaves for the page again.
func TestKajiMobileDispatchSheet(t *testing.T) {
	app, cl, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	app.Press("id:tab-more")
	app.WaitFor("id:more-surface", 3*time.Second)
	app.Press("id:tab-new")
	app.WaitFor("id:dispatch-sheet", 3*time.Second)
	app.WaitFor("id:dispatch-sheet >> id:home-dispatch", 3*time.Second)
	app.Press("id:dispatch-sheet >> id:home-config")
	// The menu can open before the daemon's provider list arrives, so wait for the demo provider's item.
	app.WaitFor("id:home-provider-demo", 5*time.Second)
	app.Press("id:home-provider-demo")
	app.Type("id:dispatch-sheet >> id:home-dispatch", "Summarize the open work")
	app.Press("id:dispatch-sheet >> id:home-dispatch >> label:Dispatch")
	app.WaitForGone("id:dispatch-sheet", 5*time.Second)
	app.WaitFor("id:mobile-workspace-header", 8*time.Second)
	app.WaitForGone("id:more-surface", 3*time.Second)
	app.WaitForGone("id:tabbar", 3*time.Second)

	// Back returns to More, where ＋ was pressed. A task dispatched over Spaces likewise opens its workspace in place of the list.
	expireToasts(app)
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	app.Press("id:tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.Press("id:tab-new")
	app.WaitFor("id:dispatch-sheet >> id:home-dispatch", 3*time.Second)
	app.Type("id:dispatch-sheet >> id:home-dispatch", "List the flaky tests")
	app.Press("id:dispatch-sheet >> id:home-dispatch >> label:Dispatch")
	app.WaitForGone("id:dispatch-sheet", 5*time.Second)
	app.WaitForGone("id:spaces-surface", 8*time.Second)
	app.WaitFor("id:mobile-workspace-header", 3*time.Second)
	expireToasts(app)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	tabSelected(t, app, "tab-spaces")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 2 {
		t.Fatalf("dispatched workspaces: %v %+v", err, list)
	}
}

// TestKajiMobileHomeRows covers Home's rows on a phone: no row keeps a selection highlight, neither the first one, which the keys would act on at a desk, nor one tapped open and come back from; and Snooze is on the row itself, not only in its long-press menu.
func TestKajiMobileHomeRows(t *testing.T) {
	app, cl, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ready := func(title, prompt string) protocol.CreateWorkspaceResponse {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: prompt})
		if err != nil || res.Agent == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Agent.ID, 15000); err != nil {
			t.Fatal(err)
		}
		return res
	}
	notes := ready("release-notes", "Draft the release notes")
	docs := ready("docs-refresh", "Refresh the getting started guide")
	hang, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "nightly-build", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "Tail the build log and hang forever"})
	if err != nil || hang.Agent == nil {
		t.Fatalf("create nightly-build: %v", err)
	}
	app.WaitFor("id:home-surface", 5*time.Second)
	for _, w := range []string{notes.Workspace.ID, docs.Workspace.ID} {
		app.WaitFor("id:home-section-ready >> id:home-row-"+w, 8*time.Second)
	}
	// Under -target the platform's own idiom applies, which is a phone only on a phone.
	unmarked := func(when string, ids ...string) {
		t.Helper()
		if !headless() {
			return
		}
		for _, w := range ids {
			if bg := app.Find("id:home-row-" + w).Style.Background; bg != 0 {
				t.Fatalf("%s: row %s is highlighted (%v) on a phone", when, w, bg)
			}
		}
	}
	app.Settle()
	unmarked("on landing", notes.Workspace.ID, docs.Workspace.ID)

	// A tapped row opens its workspace; back on Home it is not left highlighted.
	app.WaitFor("id:home-section-working", 8*time.Second)
	app.Press("id:home-section-toggle-working")
	app.WaitFor("id:home-select-"+hang.Workspace.ID, 5*time.Second)
	app.Press("id:home-select-" + hang.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	expireToasts(app)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:home-row-"+hang.Workspace.ID, 3*time.Second)
	app.Settle()
	app.Screenshot("mobile/home-rows")
	unmarked("back from a tapped row", hang.Workspace.ID, docs.Workspace.ID)

	// Snooze is on the row: its menu snoozes the workspace, which moves to Snoozed.
	app.WaitFor("id:home-row-"+docs.Workspace.ID+" >> id:home-snooze-"+docs.Workspace.ID, 3*time.Second)
	app.Press("id:home-snooze-" + docs.Workspace.ID)
	app.WaitFor("id:ws-snooze-tomorrow-"+docs.Workspace.ID, 3*time.Second)
	app.Screenshot("mobile/home-rows-snooze")
	app.Press("id:ws-snooze-tomorrow-" + docs.Workspace.ID)
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.ID == docs.Workspace.ID {
				return w.IsSnoozed(time.Now())
			}
		}
		return false
	})
	app.WaitForGone("id:home-section-ready >> id:home-row-"+docs.Workspace.ID, 3*time.Second)
	app.WaitFor("id:home-section-snoozed", 3*time.Second)

	// A phone turned sideways is wider than the compact breakpoint but still has no detail pane and shows no selection, so a tap still opens the row rather than selecting it unseen.
	if !headless() {
		return
	}
	app.Resize(844, 390)
	app.WaitForGone("id:tabbar", 3*time.Second)
	app.Settle()
	unmarked("sideways", notes.Workspace.ID)
	app.WaitFor("id:home-row-"+notes.Workspace.ID+" >> id:home-snooze-"+notes.Workspace.ID, 3*time.Second)
	app.Press("id:home-select-" + notes.Workspace.ID)
	app.WaitForGone("id:home-surface", 3*time.Second)
}
