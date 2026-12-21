//go:build !js

package mobile

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# mobile share\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	return app, cl, repo
}

// MobileShell covers the phone layout: it lands on Home with the tab bar; a permission is approved on its Home row without leaving Home; More lists every destination and host action by name, opens Fleet in its place and comes back; a workspace covers the tab bar and back returns to the page it was opened from without stopping its agent; a row's long press offers Done and Snooze; the diff stat opens Review as a full-screen sheet that keeps the attention slot; and Ship shows over the composer while the agent is idle with changes to deliver.
func MobileShell(t *testing.T) {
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
	pending := func(agentID string) int { return len(fixture.AgentAttention(t, cl, agentID).PendingPermissions) }

	// 1. The app lands on Home with the tab bar, Home selected.
	app.WaitFor("id:home-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-home")

	// 2. A permission and a question wait on Home; Approve on the permission's row answers it in place.
	build := create("fix-auth-401", "Run shell verification with permission")
	ask := create("api-pagination", "Ask a question about storage")
	app.WaitUntil(10*time.Second, func() bool { return pending(build.Agent.ID) == 1 })
	app.WaitFor("id:home-approve-"+build.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-option-"+ask.Workspace.ID+"-1", 5*time.Second)
	app.WaitFor(fixture.MobileTabSelector(0)+" >> text:2", 3*time.Second)
	app.Settle()
	app.Screenshot("mobile/after-home")
	app.Press("id:home-approve-" + build.Workspace.ID)
	app.WaitUntil(8*time.Second, func() bool { return pending(build.Agent.ID) == 0 })
	if !app.Exists("id:home-surface") || app.Exists("id:workspace-surface") {
		t.Fatal("approving on the row left Home")
	}

	// 3. More shows common destinations and groups. Fleet opens in place and back returns to the list, then Home.
	fixture.PressMobileTab(app, 3)
	app.WaitFor("id:more-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-settings")
	for _, item := range []string{"Usage", "Projects", "Agent Fleet", "Automations", "General", "Agents", "Code", "Connections"} {
		app.WaitFor("id:more-list >> text:"+item, 3*time.Second)
	}
	app.WaitForGone("id:settings-nav-providers", 3*time.Second)
	app.Screenshot("mobile/after-more")
	app.Press("id:settings-group-agents")
	app.WaitFor("id:more-list >> text:Providers", 3*time.Second)
	app.Press("id:settings-group-agents")
	app.WaitForGone("id:settings-nav-providers", 3*time.Second)
	app.Press("id:more-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	fixture.TabSelected(t, app, "tab-settings")
	// Back closes a toast first, as it does any layer over the page.
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-home")

	// 4. A workspace opened from Home covers the tab bar; back returns to Home and its agent keeps running.
	hang := create("nightly-build", "Tail the build log and hang forever")
	app.WaitFor("id:home-section-working", 8*time.Second)
	app.Press("id:home-section-toggle-working")
	app.WaitFor("id:home-select-"+hang.Workspace.ID, 5*time.Second)
	app.Press("id:home-select-" + hang.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.WaitFor("id:agent-composer >> text:Stop", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-home")
	fixture.AgentKeepsRunning(t, cl, hang.Agent.ID, "back")

	// 5. A row's long press, or a secondary click, offers Done and Snooze.
	row := "id:home-row-" + hang.Workspace.ID
	if fixture.Headless() {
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
	fixture.PressMobileTab(app, 1)
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
	fixture.RevealRow(app, build.Workspace.ID)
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
	app.WaitFor("id:pane-sheet >> id:radio-instrument", 3*time.Second)
	app.WaitForGone("id:pane-sheet >> id:diff-mode-select", 3*time.Second)
	app.Press("id:radio-instrument")
	app.WaitFor("id:pane-sheet >> id:diff-mode-select", 3*time.Second)
	app.Press("id:radio-instrument")
	app.WaitForGone("id:pane-sheet >> id:diff-mode-select", 3*time.Second)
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
	fixture.TabSelected(t, app, "tab-spaces")
}

// MobileNewTask covers starting work on the phone: Spaces' ＋ goes to Home's dispatch bar, a dispatched task opens its workspace over the tab bar, and back returns to Home.
func MobileNewTask(t *testing.T) {
	app, cl, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	fixture.PressMobileTab(app, 1)
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.Press("id:sidebar-new")
	app.WaitForGone("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-home")
	app.WaitFor("id:home-dispatch", 3*time.Second)
	if app.Exists("id:new-workspace-dialog") {
		t.Fatal("an existing project must open the task composer without a workspace dialog")
	}
	app.Press("id:home-config")
	// The menu can open before the daemon's provider list arrives, so wait for the demo provider's item.
	app.WaitFor("id:home-provider-demo", 5*time.Second)
	app.Press("id:home-provider-demo")
	app.Type("id:home-dispatch", "Summarize the open work")
	app.Press("id:home-dispatch >> label:Dispatch")
	app.WaitFor("id:mobile-workspace-header", 8*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-home")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("dispatched workspaces: %v %+v", err, list)
	}
}

// MobileHomeRows covers Home's rows on a phone: no row keeps a selection highlight, neither the first one, which the keys would act on at a desk, nor one tapped open and come back from; and Snooze is on the row itself, not only in its long-press menu.
func MobileHomeRows(t *testing.T) {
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
		if !fixture.Headless() {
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
	fixture.ExpireToasts(app)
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
	if !fixture.Headless() {
		return
	}
	app.Resize(844, 390)
	// A landscape handset keeps the radio channels and the same host.
	app.WaitFor("id:tab-bar", 3*time.Second)
	if app.Exists("id:campus-floor") {
		t.Fatal("a rotated phone mounted the desktop world")
	}
	app.Settle()
	unmarked("sideways", notes.Workspace.ID)
	app.WaitFor("id:home-row-"+notes.Workspace.ID+" >> id:home-snooze-"+notes.Workspace.ID, 3*time.Second)
	app.Press("id:home-select-" + notes.Workspace.ID)
	app.WaitForGone("id:home-surface", 3*time.Second)
}

func StudioMobile(t *testing.T) {
	app, host, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	fixture.PressMobileTab(app, 3)
	app.WaitFor("id:more-studio", 3*time.Second)
	app.Press("id:more-studio")
	app.WaitFor("id:studio-terminal", 5*time.Second)
	app.WaitFor("id:home-host", 3*time.Second)
	if app.Exists("id:studio-gpu") || app.Exists("id:studio-floor") {
		t.Fatal("phone should not mount a 3D scene")
	}
	app.Screenshot("studio/terminal")
	for _, room := range []string{"product", "design", "engineering", "launch"} {
		app.Press("id:studio-room-" + room)
		app.Type("id:studio-brief", "Calendar "+room)
		app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:studio-assign") })
		app.Press("id:studio-assign")
		app.WaitFor("id:studio-accept", 18*time.Second)
		app.Press("id:studio-accept")
		app.WaitForGone("id:studio-accept", 5*time.Second)
	}
	app.WaitFor("id:studio-trophy", 5*time.Second)
	app.Advance(time.Second)
	app.Screenshot("studio/phone")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil || len(items) != 4 {
		t.Fatal("missing assignments on host", len(items), err)
	}
	for _, it := range items {
		if it.Status != protocol.BotItemClosed || it.WorkspaceID != items[0].WorkspaceID || it.Studio == nil {
			t.Fatal("phone did not advance same host workspace")
		}
	}
	app.Press("id:studio-compose")
	app.Press("id:studio-reset")
	app.WaitForGone("id:studio-trophy", 3*time.Second)
	// The second client acts as the computer. Its changes must reach an
	// already open phone console without a manual refresh.
	next, err := host.StudioOrder(ctx, protocol.StudioOrder{BotID: items[0].BotID, Room: "product", Seats: 1, Brief: "Computer assignment"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:studio-item-"+next.ID, 5*time.Second)
	app.WaitFor("id:studio-accept", 15*time.Second)
	app.Press("id:studio-accept")
	app.WaitForGone("id:studio-accept", 5*time.Second)
}

// CampusPairing starts with no daemon URL or preselected host. The only
// workspace comes from the daemon the player pairs from the console.
func CampusPairing(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("requires the simulated phone idiom with no preconfigured host")
	}
	host, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	cl := fixture.DialTestDaemon(t, host)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Host assignment", InitialAgent: &protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:campus-pair", 3*time.Second)
	if app.Exists("id:campus-gpu") || app.Exists("id:home-surface") {
		t.Fatal("unpaired phone was given a local workspace")
	}
	app.Press("id:campus-add-host")
	app.Type("id:add-host-name", "Host computer")
	app.Type("id:add-host-url", host.WSURL())
	app.Press("id:add-host-submit")
	app.WaitFor("id:campus-ribbon >> text:Host computer", 6*time.Second)
	app.WaitFor("id:field-radio", 5*time.Second)
	app.Press("id:radio-choice-1")
	app.Press("id:radio-choice-0")
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:quest-seal") })
	app.Press("id:quest-seal")
	app.WaitFor("id:radio-choice-0 >> text:/Accept milestone/", 18*time.Second)
	app.Press("id:radio-choice-0")
	app.WaitFor("id:field-radio >> text:/150 XP/", 5*time.Second)
	if app.Exists("id:campus-floor") || app.Exists("id:tabbar") {
		t.Fatal("radio opened a local game or desktop tools")
	}
	app.Press("id:radio-tools")
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.PressMobileTab(app, 1)
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 8*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", 4*time.Second)
}
