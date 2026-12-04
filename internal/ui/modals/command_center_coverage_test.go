package modals

import (
	"net"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

// legacyVisibleActions are the buttons the app showed before the redesign, by test ID, with the palette row that reaches the same action. A unit that removes one of these buttons keeps its action reachable from the command center.
var legacyVisibleActions = []struct {
	button string
	label  func(*core.Scope) string
}{
	{"btn-command-center", locales.CommandCenter},
	{"btn-sidebar-arena", locales.FleetLaunchArena},
	{"btn-new-workspace", locales.NewWorkspace},
	{"btn-sidebar-inbox", locales.SidebarInbox},
	{"btn-sidebar-group", locales.ShellGroupByProject},
	{"btn-sidebar-active-first", locales.SidebarActiveFirst},
	{"btn-manage-labels", locales.LabelsTitle},
	{"btn-toggle-archived", locales.SidebarArchived},
	{"nav-bots", locales.ShellNavBots},
	{"nav-fleet", locales.NavFleet},
	{"nav-projects", locales.NavProjects},
	{"nav-sessions", locales.NavSessions},
	{"nav-schedules", locales.NavSchedules},
	{"nav-workflows", locales.NavWorkflows},
	{"nav-usage", locales.NavUsage},
	{"nav-plugins", locales.NavPlugins},
	{"nav-settings", locales.NavSettings},
	{"btn-pair-device", locales.HostPair},
	{"btn-add-host", locales.HostAdd},
	{"btn-toggle-sidebar", locales.SidebarToggle},
	{"btn-toggle-explorer", locales.ExplorerToggle},
	{"btn-split-pane", locales.PaneSplitRight},
	{"btn-search-chats", locales.SearchChatsTitle},
	{"btn-import-session", locales.ImportSessionTitle},
	{"btn-context-window-details", locales.ContextWindowTitle},
	{"btn-export-chat", locales.ChatExportMarkdown},
	{"btn-side-chat", locales.SideChatAsk},
	{"btn-fork-agent", locales.AgentFork},
	{"btn-regenerate-agent-title", locales.TitleRegenerate},
	{"btn-move-agent", locales.AgentMoveAction},
	{"btn-copy-agent-link", locales.ComposerCopyAgentLink},
	{"btn-archive-agent", locales.AgentArchive},
	{"btn-new-agent", locales.AgentNew},
	{"btn-voice-overlay", locales.VoiceOverlayTitle},
	{"editor-find-toggle", locales.ShellFindInPane},
	{"composer-stash", locales.ComposerStash},
	{"welcome-start-demo", locales.WelcomeStartDemo},
	{"tab-chat", locales.PaneChat},
	{"tab-terminal", locales.PaneTerminal},
	{"tab-editor", locales.PaneEditor},
	{"tab-diff", locales.PaneDiff},
	{"tab-git", locales.PaneGit},
	{"tab-browser", locales.PaneBrowser},
	{"tab-scripts", locales.PaneScripts},
}

// paletteRows renders the command center's rows for a workspace with an agent on screen and a composer draft, where every context-dependent row shows, and returns them with the scope they were built in. The app connects to a port nothing listens on, so no host replaces the workspace.
func paletteRows(t *testing.T) (*nsgotest.App, *state.AppState, func() ([]base.CommandItem, *core.Scope)) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()
	var app *state.AppState
	var items []base.CommandItem
	var scope *core.Scope
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return core.Dynamic(func(cx *core.Scope) core.Node {
			items, scope = commandItems(cx, app, nil), cx
			return core.Group{}
		})
	}, nsgotest.Idiom(core.IdiomDesktop))
	ui.Post(func() {
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Demo"}})
		app.SelectedWorkspaceID.Set("ws-1")
		app.Agents.Set([]protocol.AgentSnapshot{{ID: "agent-1", WorkspaceID: "ws-1", Title: "Fix login"}})
		app.SelectedAgentID.Set("agent-1")
		app.ComposerDraft.Set("draft")
	})
	ui.Settle()
	return ui, app, func() ([]base.CommandItem, *core.Scope) { return items, scope }
}

func TestEveryShortcutActionHasAPaletteRow(t *testing.T) {
	_, app, rows := paletteRows(t)
	items, cx := rows()
	for _, a := range state.ShortcutActions {
		label := shortcuts.Label(cx, a.ID)
		i := slices.IndexFunc(items, func(it base.CommandItem) bool { return it.Label == label })
		if i < 0 {
			t.Errorf("%s (%q) has no command center row", a.ID, label)
			continue
		}
		// A list's, a slot's or the Review pane's key works only while that view has the focus, so its verb row does not show it.
		if a.Scope.Focused() {
			continue
		}
		if want := core.Untracked(cx, func() string { return app.Shell.ShortcutCombo(a.ID) }); items[i].Shortcut != want {
			t.Errorf("%s's row shows key %q, want the bound %q", a.ID, items[i].Shortcut, want)
		}
	}
}

func TestPaletteRowsFollowRebinds(t *testing.T) {
	ui, app, rows := paletteRows(t)
	ui.Post(func() {
		app.Shell.SetShortcut("search.chats", "mod+alt+j")
		app.Shell.SetShortcut("command-center.files", "")
	})
	ui.Settle()
	items, _ := rows()
	for id, want := range map[string]string{"action:search-chats": "mod+alt+j", "shortcut:command-center.files": ""} {
		i := slices.IndexFunc(items, func(it base.CommandItem) bool { return it.ID == id })
		if i < 0 || items[i].Shortcut != want {
			t.Fatalf("row %s after a rebind: %+v, want key %q", id, items, want)
		}
	}
}

func TestLegacyVisibleActionsStayInThePalette(t *testing.T) {
	_, _, rows := paletteRows(t)
	items, cx := rows()
	for _, b := range legacyVisibleActions {
		label := b.label(cx)
		found := slices.ContainsFunc(base.FilterCommands(items, label), func(it base.CommandItem) bool {
			return it.Label == label || slices.Contains(it.Keywords, label)
		})
		if !found {
			t.Errorf("button %s's action (%q) cannot be found in the command center", b.button, label)
		}
	}
}
