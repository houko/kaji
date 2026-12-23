//go:build !js

package acceptance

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
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startShellNavApp starts the app against a fresh daemon and hands back the window's state, so the walk can check what each press changed.
func startShellNavApp(t *testing.T, w, h core.Points, extra ...nsgotest.Option) (*nsgotest.App, *server.Daemon, func() *state.AppState) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil)}, extra...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, opts...)
	return app, d, func() *state.AppState { return st }
}

// AcceptShellNavigation walks the app shell end to end: the empty sidebar, Home, the workspace list and its sections, the search box and command center, the footer's destinations, More, usage and host switcher, the global shortcuts, Escape, focus mode, the compact layout's tabs and back, and the quit guard.
func AcceptShellNavigation(t *testing.T) {
	app, d, appState := startShellNavApp(t, 1280, 820)
	st := appState()
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Empty state: Home is selected, the list offers a new task or the demo.
	app.WaitFor("id:left-sidebar", 5*time.Second)
	app.WaitFor("id:sidebar-empty-demo", 5*time.Second)
	app.WaitFor("id:sidebar-empty-new", time.Second)
	app.WaitFor("id:home-surface", 5*time.Second)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
	app.Settle()
	app.Screenshot("shell-nav/01-empty")

	// Before the first project Home has no dispatch bar: the empty list's New task, the header's + and mod+n open the new workspace dialog instead of doing nothing.
	app.Press("id:sidebar-empty-new")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/01b-empty-new-task")
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	app.Press("id:sidebar-new")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	app.Key("mod+n")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	if fixture.ReadState(app, st.Home.FocusDispatch.GetUntracked) {
		t.Fatal("New task left a pending dispatch focus request on an empty host")
	}

	// 2. The demo workspace from the empty list opens it.
	app.Press("id:sidebar-empty-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() != "" })
	demoID := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	app.WaitFor("id:ws-row-"+demoID, 5*time.Second)
	app.WaitForGone("id:sidebar-empty-demo", 3*time.Second)

	// A second workspace on the daemon shows up in the list.
	second := filepath.Join(t.TempDir(), "notes-app")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: second, Title: "notes-app"})
	if err != nil {
		t.Fatal(err)
	}
	otherID := created.Workspace.ID
	fixture.RevealRow(app, otherID)
	app.Settle()
	app.Screenshot("shell-nav/02-workspace-list")

	// 3. Home row and mod+8 go Home; a row opens its workspace.
	app.Press("id:nav-home")
	app.WaitFor("id:home-surface", 3*time.Second)
	if !fixture.ReadState(app, st.HomeShown) {
		t.Fatal("Home row did not show Home")
	}
	app.Press("id:ws-row-" + otherID)
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() == otherID && !st.HomeShown() })
	app.Key("mod+8")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:ws-row-" + otherID)
	app.WaitFor("id:workspace-surface", 3*time.Second)

	// mod+] and mod+[ walk the list's workspaces.
	before := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	app.Key("mod+]")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() != before })
	app.Key("mod+[")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() == before })

	// 4. Sections collapse and expand, and remember it.
	var secKey string
	for _, sec := range fixture.ReadState(app, st.Shell.SidebarSections) {
		for _, w := range sec.Workspaces {
			if w.ID == otherID {
				secKey = sec.Key
			}
		}
	}
	if secKey == "" {
		t.Fatal("no sidebar section lists the second workspace")
	}
	app.Press("id:sidebar-section-" + secKey)
	app.WaitForGone("id:ws-row-"+otherID, 3*time.Second)
	if !fixture.ReadState(app, func() bool { return st.Shell.SectionCollapsed(secKey) }) {
		t.Fatal("section press did not collapse it")
	}
	app.Settle()
	app.Screenshot("shell-nav/03-section-collapsed")
	app.Press("id:sidebar-section-" + secKey)
	app.WaitFor("id:ws-row-"+otherID, 3*time.Second)

	// Pin from the keyboard: a Pinned section holds the workspace.
	app.Press("id:ws-row-" + otherID)
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() == otherID })
	app.Key("mod+shift+p")
	app.WaitFor("id:sidebar-section-inbox:pinned", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		ws, err := cl.ListWorkspaces(ctx, false)
		if err != nil {
			return false
		}
		for _, w := range ws {
			if w.ID == otherID {
				return w.Pinned
			}
		}
		return false
	})
	app.Settle()
	app.Screenshot("shell-nav/04-pinned")
	app.Key("mod+shift+p")
	app.WaitForGone("id:sidebar-section-inbox:pinned", 5*time.Second)

	// 5. The list's filter narrows the rows by title.
	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-show-filter", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/05-list-options")
	app.Press("id:sidebar-show-filter")
	app.WaitFor("id:sidebar-filter", 3*time.Second)
	app.Type("id:sidebar-filter", "notes")
	app.WaitForGone("id:ws-row-"+demoID, 3*time.Second)
	app.WaitFor("id:ws-row-"+otherID, 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/06-filtered")
	app.Press("id:sidebar-options")
	app.Press("id:sidebar-show-filter")
	app.WaitForGone("id:sidebar-filter", 3*time.Second)
	fixture.RevealRow(app, demoID)

	// 6. The search box opens the command center on the workspaces; Escape closes it.
	app.Press("id:sidebar-search")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	if !fixture.ReadState(app, st.Shell.CommandWorkspacesOnly.GetUntracked) {
		t.Fatal("sidebar search did not open the workspaces-only palette")
	}
	app.Type("id:command-center-palette >> role:textbox", "notes")
	app.WaitFor("id:command-center-palette >> role:option >> text:notes-app", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/07-search-workspaces")
	// The first Escape clears the query, the second closes the palette.
	app.Key("escape")
	app.Settle()
	if !app.Exists("id:command-center-palette") {
		t.Fatal("Escape with a query closed the palette instead of clearing it")
	}
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	if fixture.ReadState(app, st.Shell.CommandWorkspacesOnly.GetUntracked) {
		t.Fatal("closing the palette left it in workspaces-only mode")
	}

	// mod+k opens the full palette, mod+k again closes it; a row runs its command.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/08-command-center")
	app.Key("mod+k")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	// The View menu's Command Center, whose key equivalent takes mod+k before the window on a Mac, toggles it as the key does.
	app.ChooseMenu("View", "Command Center")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.ChooseMenu("View", "Command Center")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "zzzz-no-such-command")
	app.WaitFor("id:command-center-palette >> text:No matching commands", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/09-command-center-empty")
	app.Key("escape")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	fixture.RunPaletteCommand(app, "Fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)

	// 7. Footer destinations.
	app.Press("id:nav-automations")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.ActiveNav.GetUntracked() == state.NavAutomations })
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	// Settings shows no sidebar; its header goes back to where it opened from.
	if app.Exists("id:sidebar-list") {
		t.Fatal("Settings shows the sidebar")
	}
	fixture.LeaveSettings(app)
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.ActiveNav.GetUntracked() == state.NavAutomations })
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Key("mod+8")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Key("mod+0")
	app.WaitFor("id:screen-fleet", 3*time.Second)

	// More: Projects, Import session, Pair and Add host.
	app.Press("id:nav-more")
	app.WaitFor("id:nav-projects", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/10-more-menu")
	app.Press("id:nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	fixture.OpenFromMore(app, "nav-import-session")
	app.WaitFor("id:import-session-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:import-session-dialog", 3*time.Second)
	fixture.OpenFromMore(app, "nav-more-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)
	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// Usage widget opens the usage dialog.
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/11-usage")
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)

	// Host switcher: the local host with its dot; Hosts… opens the hosts settings.
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-pair", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/12-host-switcher")
	app.Press("text:Hosts…")
	app.WaitFor("id:screen-settings", 3*time.Second)
	if section := fixture.ReadState(app, st.SettingsSection.GetUntracked); section != "hosts" {
		t.Fatalf("Hosts… opened settings section %q", section)
	}
	fixture.LeaveSettings(app)
	app.Press("id:btn-host-status")
	app.Press("id:host-menu-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// 8. Global shortcuts: the shortcuts dialog, sidebar, theme and focus mode.
	app.Key("mod+/")
	app.WaitFor("id:shortcuts-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/13-shortcuts-dialog")
	// The key that opened it closes it again.
	app.Key("mod+/")
	app.WaitForGone("id:shortcuts-dialog", 3*time.Second)
	app.Key("mod+/")
	app.WaitFor("id:shortcuts-dialog", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:shortcuts-dialog", 3*time.Second)

	app.Key("mod+b")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Key("mod+b")
	app.WaitFor("id:left-sidebar", 3*time.Second)

	theme0 := fixture.ReadState(app, st.AppearancePref.GetUntracked)
	app.Key("mod+alt+t")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.AppearancePref.GetUntracked() != theme0 })
	app.Settle()
	app.Screenshot("shell-nav/14-theme-cycled")
	offStart := func() bool {
		return st.AppearancePref.GetUntracked() != theme0 || st.Shell.ThemeVariant.GetUntracked() != ""
	}
	for i := 0; fixture.ReadState(app, offStart); i++ {
		if i > len(state.ThemeChoices) {
			t.Fatal("theme.cycle never came back to the starting theme")
		}
		app.Key("mod+alt+t")
		app.Settle()
	}

	app.Press("id:ws-row-" + demoID)
	app.WaitFor("id:workspace-surface", 3*time.Second)
	app.Key("mod+.")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/15-focus-mode")
	app.Key("mod+.")
	app.WaitFor("id:left-sidebar", 3*time.Second)

	// mod+n opens Home's dispatch bar for a new task.
	app.Key("mod+n")
	app.WaitFor("id:home-dispatch-bar", 3*time.Second)
	app.Press("id:ws-row-" + demoID)
	app.WaitFor("id:workspace-surface", 3*time.Second)

	// 9. Escape with nothing open and no agent running neither navigates nor errors.
	nav := fixture.ReadState(app, st.ActiveNav.GetUntracked)
	ws := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	app.Key("escape")
	app.Settle()
	if fixture.ReadState(app, func() bool { return st.ActiveNav.GetUntracked() != nav || st.SelectedWorkspaceID.GetUntracked() != ws }) {
		t.Fatal("Escape in an idle workspace navigated away")
	}

	// 10. The notices bell shows while the host has something to say, and lists it.
	app.Post(func() {
		st.Lifecycle.KeepAwake.Set(protocol.KeepAwakeStatus{Mode: protocol.KeepAwakeAgent, Supported: true, Active: true})
	})
	fixture.OpenNotices(app, "sidebar-keep-awake")
	app.Settle()
	app.Screenshot("shell-nav/15b-notices")
	app.Key("escape")
	app.WaitForGone("id:sidebar-keep-awake", 3*time.Second)

	// 11. Quit with no agents running goes through at once.
	app.RequestQuit(false)
	if app.Quits != 1 {
		t.Fatalf("quit with no running agents was held (%d quits)", app.Quits)
	}

	// 12. Compact layout: tab bar, Spaces, More and back.
	app.Resize(420, 820)
	// A workspace fills a compact window without the tab bar; Home brings it back.
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.Key("mod+8")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/16-compact-home")
	fixture.PressMobileTab(app, "tab-settings")
	app.WaitFor("id:more-surface", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/17-compact-more")
	app.Press("id:more-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	// Settings covers the tab it was opened from.
	app.Back()
	app.WaitFor("id:home-surface", 3*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.Settle()
	app.Screenshot("shell-nav/18-compact-spaces")
	app.Press("id:ws-row-" + demoID)
	app.WaitFor("id:workspace-surface", 3*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	app.Resize(1280, 820)
	app.WaitFor("id:left-sidebar", 3*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
}

// MotionIsolation checks that the displayed surface drives transitions, even when background state changes in the same window.
func MotionIsolation(t *testing.T) {
	opts := []nsgotest.Option{nsgotest.Measure()}
	if fixture.Headless() {
		opts = []nsgotest.Option{nsgotest.ManualFrames()}
	}
	app, _, get := startShellNavApp(t, 1280, 820, opts...)
	st := get()
	app.WaitFor("id:sidebar-empty-demo", 5*time.Second)
	app.Press("id:sidebar-empty-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	fixture.NewAgentDraft(app)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	app.Advance(350 * time.Millisecond)
	if fixture.Headless() {
		app.LayoutAnimation = nil
		app.Post(func() {
			st.Scope.Batch(func() {
				st.TrackWorkspaceTab(st.SelectedWorkspaceID.GetUntracked())
				st.ActivePane.Set(state.PaneDesign)
			})
		})
		app.Settle()
		if app.LayoutAnimation != nil {
			t.Error("tracking a hidden workspace tab animated the whole window")
		}
		fixture.ShowDocument(app, "chat")
		app.Advance(300 * time.Millisecond)
	}
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Advance(350 * time.Millisecond)
	app.Post(func() { st.Boards.Column.Set(protocol.BoardInProgress) })
	app.Advance(60 * time.Millisecond)
	if fixture.Headless() && app.Animated("id:screen-fleet").Opacity != 1 {
		t.Error("changing a hidden board column dimmed the fleet screen")
	}
	app.Advance(300 * time.Millisecond)
	app.Post(func() { st.ActiveNav.Set(state.NavWorkspace) })
	app.WaitFor("id:ws-new-tab", 3*time.Second)
	app.Advance(350 * time.Millisecond)
	app.Post(func() {
		st.ActivePane.Set(state.PaneDesign)
		st.Scope.AfterFunc(90*time.Millisecond, func() { st.ActivePane.Set(state.PaneChat) })
		st.Scope.AfterFunc(150*time.Millisecond, func() { st.ActivePane.Set(state.PaneDesign) })
	})
	app.Settle()
	app.Advance(210 * time.Millisecond)
	if fixture.Headless() {
		if !app.Exists("id:design-brief") || app.Animated("id:primary-pane-host").Opacity != 1 {
			t.Error("rapid changes left the latest pane faded or missing")
		}
	} else {
		app.WaitFor("id:design-brief", 3*time.Second)
		app.Screenshot("motion-rapid")
	}
}

// PaneNavigation follows a pane request from an empty host through creation, navigation and cancellation.
func PaneNavigation(t *testing.T) {
	app, _, get := startShellNavApp(t, 1100, 760)
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.WaitFor("id:sidebar-empty-new", 5*time.Second)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("pane-home")
	}
	app.Key("mod+alt+8")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.WaitFor("id:new-ws-launch >> text:Design", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	app.Press("id:sidebar-new")
	app.WaitFor("id:new-ws-prompt", 3*time.Second)
	app.Type("id:new-ws-prompt", "Keep this draft private")
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)

	app.Press("id:home-design")
	app.WaitFor("id:new-ws-launch >> text:Design", 3*time.Second)
	app.Type("id:new-ws-path", t.TempDir())
	app.Type("id:new-ws-title", "Studio")
	app.Press("id:new-ws-submit")
	app.WaitFor("id:design-brief", 10*time.Second)
	if fixture.Headless() && len(get().Agents.GetUntracked()) != 0 {
		t.Fatal("creating a design launched an agent with the hidden prompt")
	}
	fixture.ShowDocument(app, "chat")
	app.Press("id:nav-home")
	app.Press("id:home-design")
	app.WaitFor("id:design-brief", 3*time.Second)
	app.Press("id:sidebar-commands")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Editor")
	app.Press("id:command-center-palette >> role:option >> text:Editor")
	app.WaitFor("id:tab-close-editor", 3*time.Second)

	app.Press("id:nav-home")
	app.Press("id:home-tools")
	app.Press("id:home-pane-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:right-explorer", 3*time.Second)
	app.Resize(390, 844)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.Press("id:pane-sheet-close")
	app.WaitForGone("id:pane-sheet", 3*time.Second)
	app.Press("id:ws-mobile-more")
	app.WaitFor("id:ws-mobile-pane-editor", 3*time.Second)
	app.Press("id:ws-mobile-pane-diff")
	app.WaitFor("id:pane-sheet >> id:pane-diff", 3*time.Second)
	app.Press("id:pane-sheet-close")
	app.Resize(1100, 760)
	app.WaitFor("id:right-explorer", 5*time.Second)
	app.WaitFor("id:nav-home", 5*time.Second)
	app.Press("id:nav-home")
	app.Press("id:home-project")
	app.Press("id:home-project-other")
	app.WaitFor("id:new-ws-prompt", 3*time.Second)
	app.Type("id:new-ws-path", t.TempDir())
	app.Type("id:new-ws-title", "Garden")
	app.Press("id:new-ws-submit")
	app.WaitFor("id:pane-chat", 10*time.Second)
	app.Press("id:nav-home")
	app.Press("id:home-design")
	app.WaitFor("id:pane-workspaces", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:pane-workspaces", 3*time.Second)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:sidebar-commands")
	app.Type("id:command-center-palette >> role:textbox", "Design")
	app.Press("id:command-center-palette >> role:option >> text:Design")
	app.WaitFor("id:pane-workspaces", 3*time.Second)
	app.Type("id:pane-workspaces >> role:textbox", "Studio")
	app.Key("enter")
	app.WaitFor("id:design-brief", 5*time.Second)
	app.WaitFor("id:ws-header >> text:Studio", 3*time.Second)
	if fixture.Headless() {
		otherID := get().SelectedWorkspaceID.GetUntracked()
		app.ChooseMenu("View", "Workspace panes", "Review")
		app.WaitFor("id:pane-diff", 3*time.Second)
		app.RightClick("id:ws-row-" + otherID)
		app.Press("id:ws-menu-panes-" + otherID)
		app.Press("id:ws-menu-pane-design-" + otherID)
		app.WaitFor("id:design-brief", 3*time.Second)
		app.Press("id:btn-toggle-explorer")
		app.Press("id:btn-toggle-sidebar")
		app.Resize(390, 844)
		app.WaitFor("id:mobile-workspace-header", 3*time.Second)
		app.Resize(1100, 760)
		app.WaitFor("id:ws-header", 3*time.Second)
		if app.Exists("id:left-sidebar") || app.Exists("id:right-explorer") {
			t.Fatal("returning to desktop reopened a panel the user closed")
		}
	}
}

// DesktopNavigation follows a task across tools without replacing its conversation.
func DesktopNavigation(t *testing.T) {
	app, _, get := startShellNavApp(t, 1280, 820)
	app.WaitFor("id:sidebar-empty-demo", 5*time.Second)
	app.WaitFor("id:home-empty", 5*time.Second)
	capture := func(name string) {
		if !fixture.Headless() {
			app.Settle()
			app.Screenshot(name)
		}
	}
	capture("ide-home")
	app.Press("id:sidebar-empty-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	fixture.NewAgentDraft(app)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	fixture.ShowDocument(app, "design")
	app.WaitFor("id:design-brief", 5*time.Second)
	capture("ide-design")
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "Design")
	capture("ide-search")
	app.WaitFor("id:scope-actions", 3*time.Second)
	app.Press("id:scope-actions")
	app.WaitFor("id:command-center-palette >> role:option >> text:Design", 3*time.Second)
	app.Key("ctrl+shift+tab")
	app.WaitFor("text:No matching commands", 3*time.Second)
	app.Press("id:scope-all")
	app.WaitFor("id:command-center-palette >> role:option >> text:Design", 3*time.Second)
	app.Key("escape")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Press("id:nav-back")
	app.WaitFor("id:design-brief", 3*time.Second)
	app.Key("mod+alt+right")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.Key("mod+alt+left")
	app.WaitFor("id:design-brief", 3*time.Second)
	app.Press("id:rail-search")
	app.WaitFor("id:scope-agents", 3*time.Second)
	app.Press("id:scope-agents")
	app.WaitFor("id:command-center-palette >> role:option >> nth=0", 3*time.Second)
	app.Key("enter")
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Press("id:nav-back")
	app.WaitFor("id:design-brief", 3*time.Second)
	fixture.ShowDocument(app, "chat")
	app.Press("id:rail-terminal")
	app.WaitFor("id:terminal-dock >> id:btn-kill-terminal", 10*time.Second)
	app.WaitFor("id:pane-chat", 3*time.Second)
	if fixture.Headless() {
		id := get().ActiveTerminalID.GetUntracked()
		app.Key("alt+f12")
		app.WaitForGone("id:terminal-dock", 3*time.Second)
		app.Key("alt+f12")
		app.WaitFor("id:terminal-dock >> id:btn-kill-terminal", 5*time.Second)
		if id == "" || id != get().ActiveTerminalID.GetUntracked() {
			t.Fatal("toggling the dock replaced the shell")
		}
	}
	app.Press("id:terminal-dock-hide")
	app.WaitForGone("id:terminal-dock", 3*time.Second)
	app.Resize(390, 844)
	app.WaitFor("id:mobile-workspace-header", 3*time.Second)
	if app.Exists("id:tool-stripe") {
		t.Fatal("desktop tool windows leaked into the phone layout")
	}
}
