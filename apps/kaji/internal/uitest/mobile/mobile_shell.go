//go:build !js

package mobile

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

	// 1. The app lands on the control room with the tab bar; Home is the next tab.
	app.WaitFor("id:control-room-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	fixture.PressMobileTab(app, "tab-home")
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.TabSelected(t, app, "tab-home")

	// 2. A permission and a question wait on Home; Approve on the permission's row answers it in place.
	build := create("fix-auth-401", "Run shell verification with permission")
	ask := create("api-pagination", "Ask a question about storage")
	app.WaitUntil(10*time.Second, func() bool { return pending(build.Agent.ID) == 1 })
	app.WaitFor("id:home-approve-"+build.Workspace.ID, 5*time.Second)
	app.WaitFor("id:home-option-"+ask.Workspace.ID+"-1", 5*time.Second)
	// A dot on the control room's tab says someone waits there; the count is in the tab's label.
	app.WaitFor("id:tab-control-waits", 3*time.Second)
	if label := app.Find(fixture.MobileTabSelector("tab-control")).Props.Label; !strings.Contains(label, "2") {
		t.Fatalf("the control room's tab is labelled %q, without the two who wait", label)
	}
	app.Settle()
	app.Screenshot("mobile/after-home")
	app.Press("id:home-approve-" + build.Workspace.ID)
	app.WaitUntil(8*time.Second, func() bool { return pending(build.Agent.ID) == 0 })
	if !app.Exists("id:home-surface") || app.Exists("id:workspace-surface") {
		t.Fatal("approving on the row left Home")
	}

	// 3. More shows common destinations and groups. Fleet opens in place and back returns to the list, then to Home, which the settings were opened from.
	fixture.PressMobileTab(app, "tab-settings")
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
	// On a desktop's renderer the list has the focus after back, which holds its rows until the key that shows the new ones.
	app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:home-section-working") || app.Exists("id:home-show-new") })
	if app.Exists("id:home-show-new") {
		app.Press("id:home-show-new")
	}
	app.WaitFor("id:home-section-working", 8*time.Second)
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
	fixture.PressMobileTab(app, "tab-spaces")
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

// MobileNewTask covers starting work on the phone: the compose key opens the workspace composer over Spaces, a dispatched task opens its workspace over the tab bar, and back returns to Spaces.
func MobileNewTask(t *testing.T) {
	app, cl, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.Press("id:compose-key")
	app.WaitFor("id:home-dispatch", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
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
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("dispatched workspaces: %v %+v", err, list)
	}
}

// MobileHomeRows covers Home's rows on a phone: no row keeps a selection highlight, neither the first one, which the keys would act on at a desk, nor one tapped open and come back from; and a swipe on a row snoozes it.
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
	fixture.PressMobileTab(app, "tab-home")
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

	// A swipe offers Snooze, whose choice moves the workspace to Snoozed.
	app.SwipeAction("id:home-select-"+docs.Workspace.ID, "snooze")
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
	// A landscape handset keeps the tab bar and the same host.
	app.WaitFor("id:tab-bar", 3*time.Second)
	if app.Exists("id:campus-floor") {
		t.Fatal("a rotated phone mounted the desktop world")
	}
	app.Settle()
	unmarked("sideways", notes.Workspace.ID)
	app.Press("id:home-select-" + notes.Workspace.ID)
	app.WaitForGone("id:home-surface", 3*time.Second)
}

// MobileControlRoom runs the phone's landing page, the desktop's Central Control Room as a list: a permission answered in its row and one answered on the employee's page, an employee stopped, a direct order, a new order and its verification command, a broadcast, and the orders page that back leaves.
func MobileControlRoom(t *testing.T) {
	app, host, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	app.WaitFor("id:control-room-surface", 6*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	for _, id := range []string{"campus-floor", "campus-gpu", "studio-gpu", "studio-floor", "field-radio", "radio-city", "radio-beach"} {
		if app.Exists("id:" + id) {
			t.Fatalf("the phone still shows %s", id)
		}
	}
	ask := func(title, prompt string) *protocol.AgentSnapshot {
		t.Helper()
		res, err := host.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: title, InitialAgent: &protocol.AgentConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: prompt})
		if err != nil || res.Agent == nil {
			t.Fatalf("create workspace %s: %v", title, err)
		}
		return res.Agent
	}
	waits := func(id string) int {
		a := fixture.AgentAttention(t, host, id)
		return len(a.PendingPermissions) + len(a.PendingQuestions)
	}
	first := ask("fix-auth-401", "Run shell verification with permission")
	second := ask("storage-choice", "Ask a question about storage")
	row := func(a *protocol.AgentSnapshot) string { return "agent:" + a.ID }

	// 1. Both wait at the top of the list, each with its answers in its row, on the narrowest phone too.
	app.WaitUntil(10*time.Second, func() bool { return waits(first.ID) == 1 && waits(second.ID) == 1 })
	app.WaitFor("id:studio-ctrl-section-0 >> id:studio-ctrl-allow-"+row(first), 8*time.Second)
	app.WaitFor("id:studio-ctrl-section-0 >> id:studio-ctrl-option-"+row(second)+"-1", 8*time.Second)
	for _, size := range []core.Size{{Width: 320, Height: 640}, {Width: 390, Height: 844}} {
		app.Resize(size.Width, size.Height)
		app.Settle()
		app.Screenshot("control/needs-you-" + strconv.Itoa(int(size.Width)))
		for _, id := range []string{"open-settings", "control-room-orders", "compose-key", "studio-ctrl-deny-" + row(first), "studio-ctrl-allow-" + row(first), "studio-ctrl-more-" + row(first), "studio-ctrl-option-" + row(second) + "-0", "studio-ctrl-option-" + row(second) + "-1"} {
			f := app.Find("id:" + id).WindowFrame()
			if f.Size.Width < 36 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > size.Width+1 {
				t.Fatalf("%s is clipped or too small for a finger at %v: %v", id, size, f)
			}
		}
	}

	// 2. An answer in the row reaches the agent, which says so there and then leaves the section.
	time.Sleep(450 * time.Millisecond) // Rows that have just moved ignore taps.
	app.Press("id:studio-ctrl-option-" + row(second) + "-1")
	app.WaitFor("id:studio-ctrl-answered-"+row(second), 3*time.Second)
	app.WaitUntil(8*time.Second, func() bool { return waits(second.ID) == 0 })
	app.Advance(2 * time.Second) // The answer stays readable for a moment on the app's clock.
	app.WaitForGone("id:studio-ctrl-section-0 >> id:studio-ctrl-emp-"+row(second), 6*time.Second)

	// 3. The page of the other shows the whole command. Allowing it there continues the agent, and the field writes to it.
	app.Press("id:studio-ctrl-emp-" + row(first))
	app.WaitFor("id:studio-ctrl-staff >> id:studio-ctrl-request-text >> text:git status --short", 4*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("control/employee")
	app.Press("id:studio-ctrl-perm-allow")
	app.WaitUntil(8*time.Second, func() bool { return waits(first.ID) == 0 })
	app.Advance(2 * time.Second)
	app.WaitForGone("id:studio-ctrl-request", 6*time.Second)
	if _, err := host.WaitForFinish(ctx, first.ID, 15000); err != nil {
		t.Fatal(err)
	}
	app.Type("id:studio-ctrl-cmd-input", "Summarize the fix")
	app.Press("id:studio-ctrl-cmd-send")
	app.WaitUntil(10*time.Second, func() bool {
		prompts, err := host.ListTimelinePrompts(ctx, first.ID)
		return err == nil && strings.Contains(fmt.Sprintf("%+v", prompts), "Summarize the fix")
	})
	// A finished run raises a toast, which would take the first back.
	if _, err := host.WaitForFinish(ctx, first.ID, 15000); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	// Its chat covers the page, and back returns to it, then to the list.
	fixture.ExpireToasts(app)
	app.Press("id:studio-ctrl-open-chat")
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.Back()
	app.WaitFor("id:studio-ctrl-staff", 4*time.Second)
	app.Back()
	app.WaitForGone("id:studio-ctrl-staff", 4*time.Second)
	fixture.TabSelected(t, app, "tab-control")

	// 4. An employee at work stops from their page.
	third := ask("watch-logs", "hang forever")
	app.WaitFor("id:studio-ctrl-section-3 >> id:studio-ctrl-emp-"+row(third), 10*time.Second)
	app.Press("id:studio-ctrl-emp-" + row(third))
	app.WaitFor("id:studio-ctrl-stop", 4*time.Second)
	app.Press("id:studio-ctrl-stop")
	app.WaitForGone("id:studio-ctrl-stop", 10*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitForGone("id:studio-ctrl-staff", 4*time.Second)

	// A swipe on their row stops them too.
	fourth := ask("watch-metrics", "hang forever")
	app.WaitFor("id:studio-ctrl-section-3 >> id:studio-ctrl-emp-"+row(fourth), 10*time.Second)
	app.SwipeAction("id:studio-ctrl-emp-"+row(fourth), "stop")
	app.WaitForGone("id:studio-ctrl-section-3 >> id:studio-ctrl-emp-"+row(fourth), 10*time.Second)
	fixture.ExpireToasts(app)

	// 5. A new order goes to the chosen department, and its sheet closes and empties once the host has it.
	app.Press("id:compose-key")
	app.WaitFor("id:studio-ctrl-compose", 3*time.Second)
	app.Press("id:studio-ctrl-project")
	app.Press("id:studio-ctrl-project-practice")
	app.Press("id:studio-ctrl-dispatch-target")
	app.WaitFor("id:studio-ctrl-recipient", 3*time.Second)
	app.Press("id:studio-ctrl-dispatch-1-design")
	app.WaitForGone("id:studio-ctrl-recipient", 3*time.Second)
	if app.Enabled("id:studio-ctrl-dispatch-send") {
		t.Fatal("an order without a brief can be sent")
	}
	app.Type("id:studio-ctrl-dispatch-input", "Draft the calendar page")
	app.WaitUntil(10*time.Second, func() bool { return app.Enabled("id:studio-ctrl-dispatch-send") })
	app.Press("id:studio-ctrl-dispatch-send")
	var order protocol.BotItem
	app.WaitUntil(12*time.Second, func() bool {
		items, err := host.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(items) != 1 {
			return false
		}
		order = items[0]
		return true
	})
	if order.Studio == nil || order.Studio.Room != "design" {
		t.Fatalf("the order went to %+v", order.Studio)
	}
	app.WaitForGone("id:studio-ctrl-compose", 5*time.Second)

	// 6. The orders page has the same order; a phone's back returns to the room.
	app.Press("id:control-room-orders")
	app.WaitFor("id:studio-item-"+order.ID, 6*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:control-room-surface", 4*time.Second)
	app.WaitForGone("id:studio-terminal", 3*time.Second)

	// 7. The same sheet speaks to everyone, with nothing left of the last order in it.
	app.Press("id:compose-key")
	app.WaitFor("id:studio-ctrl-compose", 3*time.Second)
	if got := app.Find("id:studio-ctrl-dispatch-input").Text; got != "" {
		t.Fatalf("the sheet still has %q", got)
	}
	app.Press("id:studio-ctrl-everyone")
	app.WaitFor("id:studio-ctrl-summon", 3*time.Second)
	app.Type("id:studio-ctrl-dispatch-input", "Post a short status")
	app.Settle()
	app.Screenshot("control/broadcast")
	app.Press("id:studio-ctrl-broadcast-send")
	app.WaitForGone("id:studio-ctrl-compose", 5*time.Second)

	// 8. A phone turned sideways keeps the same page. A desktop target's window that wide is not compact.
	if !fixture.Headless() {
		return
	}
	app.Resize(844, 390)
	app.WaitFor("id:control-room-surface", 3*time.Second)
	app.WaitFor("id:tab-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("control/landscape")
	if app.Exists("id:campus-floor") {
		t.Fatal("a rotated phone mounted the desktop world")
	}
}

func StudioMobile(t *testing.T) {
	app, host, _ := startMobileShellApp(t)
	app.WaitFor("id:tabbar", 5*time.Second)
	app.WaitFor("id:control-room-orders", 8*time.Second)
	app.Press("id:control-room-orders")
	app.WaitFor("id:studio-terminal", 5*time.Second)
	if app.Exists("id:studio-gpu") || app.Exists("id:studio-floor") {
		t.Fatal("phone should not mount a 3D scene")
	}
	// The first order starts from the empty page, the next ones go on in the same workspace from the order before.
	app.WaitFor("id:studio-orders-empty", 6*time.Second)
	app.Screenshot("studio/terminal")
	app.Press("id:studio-new-order")
	for i, room := range []string{"product", "design", "engineering", "launch"} {
		if i == 0 {
			// Another department takes along what was typed.
			app.Press("id:studio-department")
			app.Press("id:studio-room-data")
			app.Type("id:studio-brief", "Calendar "+room)
		} else {
			app.Press("id:studio-compose")
		}
		app.Press("id:studio-department")
		app.Press("id:studio-room-" + room)
		app.WaitForGone("id:studio-room-"+room, 3*time.Second)
		if i > 0 {
			app.Type("id:studio-brief", "Calendar "+room)
		} else if got := app.Find("id:studio-brief").Text; got != "Calendar "+room {
			t.Fatalf("the brief after another department: %q", got)
		}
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
	app.WaitForGone("id:studio-reset", 3*time.Second)

	// Back leaves the form for the order it was opened from, and the order for the list, which has all four.
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:studio-trophy", 3*time.Second)
	app.Press("id:studio-view-team")
	app.WaitFor("id:studio-npc-0", 3*time.Second)
	app.Back()
	app.WaitFor("id:studio-trophy", 3*time.Second)
	app.Back()
	app.WaitForGone("id:studio-order", 3*time.Second)
	for _, it := range items {
		app.WaitFor("id:studio-item-"+it.ID, 3*time.Second)
	}

	// The second client acts as the computer. Its changes must reach an already open list without a manual refresh, and are accepted on their row.
	next, err := host.StudioOrder(ctx, protocol.StudioOrder{BotID: items[0].BotID, Room: "product", Seats: 1, Brief: "Computer assignment"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:studio-item-"+next.ID, 5*time.Second)
	app.WaitFor("id:studio-accept-"+next.ID, 15*time.Second)
	app.Screenshot("studio/orders")
	app.Press("id:studio-accept-" + next.ID)
	app.WaitForGone("id:studio-accept-"+next.ID, 5*time.Second)

	// The operations open over the list, and back closes them a level at a time before it leaves for the control room.
	app.Press("id:studio-operations")
	app.WaitFor("id:studio-ops-3", 6*time.Second)
	app.Press("id:studio-ops-3")
	app.WaitFor("id:studio-ops-save", 3*time.Second)
	app.Back()
	app.WaitFor("id:studio-ops-0", 3*time.Second)
	app.Back()
	app.WaitForGone("id:studio-ops-page", 3*time.Second)
	app.WaitFor("id:studio-item-"+next.ID, 3*time.Second)
	app.Back()
	app.WaitFor("id:control-room-surface", 4*time.Second)
}

// CampusPairing starts with no daemon URL or preselected host. The only
// workspace comes from the daemon the player pairs from the pairing page.
func CampusPairing(t *testing.T) {
	if !fixture.Headless() && !strings.HasPrefix(nsgotest.Target(), "ios") {
		t.Skip("requires a phone idiom with no preconfigured host")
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
	app.WaitFor("id:add-host-url", 3*time.Second)
	if app.Enabled("id:add-host-submit") || app.Exists("id:add-host-name") || app.Exists("id:tailnet-device") {
		t.Fatal("the empty form asks for more than a link")
	}
	app.Settle()
	app.Screenshot("pairing/add-computer")
	app.Type("id:add-host-url", "nonsense")
	app.Press("id:add-host-submit")
	app.WaitFor("id:add-host-error >> text:not a Kaji pairing link", 3*time.Second)
	app.Settle()
	app.Screenshot("pairing/add-computer-error")
	// A bare address has no name of its own.
	app.Clear("id:add-host-url")
	app.Type("id:add-host-url", host.WSURL())
	app.WaitForGone("id:add-host-error", 3*time.Second)
	app.Type("id:add-host-name", "Host computer")
	app.Press("id:add-host-submit")
	app.WaitFor("id:control-room-surface >> text:Host computer", 6*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	if app.Exists("id:campus-floor") || app.Exists("id:campus-pair") {
		t.Fatal("pairing did not open the host's control room")
	}
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 8*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", 4*time.Second)
}

// MobilePairAgain opens a phone whose computer was paired through the relay Kaji no longer has: the page says why nothing shows, and its bar pairs the computer again instead of dialing nowhere.
func MobilePairAgain(t *testing.T) {
	if !fixture.Headless() && !strings.HasPrefix(nsgotest.Target(), "ios") {
		t.Skip("requires a phone idiom with no preconfigured host")
	}
	host, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Close() })
	inv, err := host.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Idiom(core.IdiomPhone), nsgotest.Size(390, 844), nsgotest.Storage(map[string]string{
		"kaji.language":    `{"version":0,"value":"en"}`,
		"kaji.remoteHosts": `{"version":0,"value":"[{\"id\":\"office\",\"name\":\"Office\",\"url\":\"wss://relay.example.test/ws\",\"relayUrl\":\"wss://relay.example.test/ws\",\"pubKey\":\"k\"}]"}`,
	}))
	app.WaitFor("id:connect-office", 3*time.Second)
	app.Press("id:connect-office")
	app.WaitFor("id:phone-pair-again", 5*time.Second)
	if app.Exists("id:phone-reconnect") {
		t.Fatal("the bar offers to reconnect to a computer without an address")
	}
	fixture.PressMobileTab(app, "tab-home")
	app.WaitFor("id:phone-unreached >> text:paired through a relay", 3*time.Second)
	app.Settle()
	app.Screenshot("pairing/pair-again")
	for _, tab := range []string{"tab-control", "tab-spaces", "tab-bots"} {
		fixture.PressMobileTab(app, tab)
		app.WaitFor("id:phone-unreached", 3*time.Second)
		app.Settle()
		app.Screenshot("pairing/offline-" + tab)
	}
	app.Press("id:phone-pair-again")
	app.WaitFor("id:add-host-url", 3*time.Second)
	app.Type("id:add-host-url", inv.Link)
	if app.Exists("id:add-host-name") {
		t.Fatal("an invitation brings the computer's name")
	}
	app.Press("id:add-host-submit")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)
	app.WaitForGone("id:phone-offline", 8*time.Second)
}
