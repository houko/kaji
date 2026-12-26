package modals

import (
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	{"btn-sidebar-inbox", locales.ShellGroupByStatus},
	{"btn-sidebar-group", locales.ShellGroupByProject},
	{"btn-sidebar-active-first", locales.SidebarActiveFirst},
	{"btn-manage-labels", locales.LabelsTitle},
	{"btn-toggle-archived", locales.SidebarArchived},
	{"nav-home", locales.NavHome},
	{"nav-fleet", locales.NavFleet},
	{"nav-projects", locales.NavProjects},
	{"nav-sessions", locales.PaletteResumeSession},
	{"nav-schedules", locales.NavSchedules},
	{"nav-workflows", locales.NavWorkflows},
	{"nav-usage", locales.NavUsage},
	{"nav-plugins", locales.NavPlugins},
	{"nav-settings", locales.NavSettings},
	{"btn-pair-device", locales.HostPair},
	{"btn-add-host", locales.HostAdd},
	{"btn-toggle-sidebar", locales.SidebarToggle},
	{"btn-toggle-explorer", locales.ExplorerToggle},
	{"btn-split-pane", locales.PaneSplitReview},
	{"btn-search-chats", locales.SearchChatsTitle},
	{"btn-import-session", locales.ImportSessionTitle},
	{"btn-context-window-details", locales.ContextWindowTitle},
	{"btn-export-chat", locales.ChatExportMarkdown},
	{"btn-side-chat", locales.SideChatAsk},
	{"btn-fork-session", locales.SessionFork},
	{"btn-regenerate-session-title", locales.TitleRegenerate},
	{"btn-move-session", locales.SessionMoveAction},
	{"btn-copy-session-link", locales.ComposerCopySessionLink},
	{"btn-archive-session", locales.SessionArchive},
	{"btn-new-session", locales.SessionNew},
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
	{"tab-design", locales.PaneDesign},
	{"git-issues-btn", locales.GitIssuesTitle},
	{"git-linear-btn", func(*core.Scope) string { return "Linear" }},
	{"git-jira-btn", func(*core.Scope) string { return "Jira" }},
	{"btn-pr-queue-session", func(cx *core.Scope) string { return shortcuts.Label(cx, "review.sendNotes") }},
	{"btn-review-notes", locales.PaneDiff},
	{"btn-post-pr-review", locales.DiffPostPRReview},
	{"btn-voice-dictate", locales.ComposerVoice},
	{"btn-rewind-session", locales.SessionRewind},
	{"bots-new-chat", locales.SessionNew},
}

// legacyScopedActions are the buttons the app showed before the redesign whose action a prefixed search of the command center reaches: prefix and the row's label are what the user types.
var legacyScopedActions = []struct {
	button, prefix string
	label          func(*core.Scope) string
}{
	{"btn-auto-compact", ",", locales.SettingsAutoCompact},
	{"btn-attach-forge", "#", func(*core.Scope) string { return "#12 Login redirect loops" }},
	{"git-issues-btn", "#", locales.GitIssuesTitle},
}

// paletteRows renders the command center's rows for a workspace with a session on screen and a composer draft, where every context-dependent row shows, and returns them with the scope they were built in. The app connects to a port nothing listens on, so no host replaces the workspace.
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
		app.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
			info.Features.GitHost = true
			info.Features.Deploy = true
			info.Features.ImprovePrompts = true
			info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}
			return info
		})
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Demo"}})
		app.SelectedWorkspaceID.Set("ws-1")
		app.ActiveNav.Set(state.NavWorkspace)
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-1", WorkspaceID: "ws-1", Title: "Fix login", Cwd: "/demo"}})
		app.SelectedSessionID.Set("session-1")
		app.ComposerDraft.Set("draft")
		app.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, PullRequest: &protocol.PullRequestInfo{Number: 7, Title: "Fix login", State: "open"}})
		app.ForgeComposer.Items.Set([]protocol.ForgeItem{{Kind: protocol.ForgeItemIssue, Forge: "github", Number: 12, Title: "Login redirect loops"}})
	})
	ui.Settle()
	return ui, app, func() ([]base.CommandItem, *core.Scope) { return items, scope }
}

func TestEveryShortcutActionHasAPaletteRow(t *testing.T) {
	_, app, rows := paletteRows(t)
	items, cx := rows()
	for _, a := range state.ShortcutActions {
		if a.Scope == state.ScopeSlot || a.Scope == state.ScopeList {
			// The attention slot's rows show while their card does (TestAttentionSlotPaletteRows), Home's list rows while Home shows a row they apply to (TestHomeListPaletteRows).
			continue
		}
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

func TestAttentionSlotPaletteRows(t *testing.T) {
	ui, app, rows := paletteRows(t)
	question := protocol.SessionQuestionRequest{ID: "q-1", SessionID: "session-1", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
	}}
	ui.Post(func() {
		app.Sessions.Set([]protocol.SessionSnapshot{{
			ID: "session-1", WorkspaceID: "ws-1", Title: "Fix login",
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-1", ToolName: "Bash"}},
			PendingQuestions:   []protocol.SessionQuestionRequest{question},
		}})
	})
	ui.Settle()
	shown := func() map[string]bool {
		items, _ := rows()
		out := map[string]bool{}
		for _, it := range items {
			// attention.focus is a global key with a row of its own.
			if id, ok := strings.CutPrefix(it.ID, "shortcut:attention."); ok && id != "focus" {
				out[id] = true
				if it.Shortcut != "" {
					t.Errorf("slot row %s shows key %q, which works only in the slot", it.ID, it.Shortcut)
				}
			}
		}
		return out
	}
	want := func(ids ...string) {
		t.Helper()
		got := shown()
		if len(got) != len(ids) {
			t.Fatalf("slot rows %v, want %v", got, ids)
		}
		for _, id := range ids {
			if !got[id] {
				t.Fatalf("slot rows %v, want %v", got, ids)
			}
		}
	}
	// The permission on show: its verbs and the stepper.
	want("approve", "approve_always", "deny", "next", "prev")
	// The question on show: answer and its two options.
	ui.Post(func() { app.Slot.Step(1) })
	ui.Settle()
	want("approve", "option.1", "option.2", "next", "prev")
}

func TestHomeListPaletteRows(t *testing.T) {
	ui, app, rows := paletteRows(t)
	shown := func() map[string]bool {
		items, _ := rows()
		out := map[string]bool{}
		for _, it := range items {
			if id, ok := strings.CutPrefix(it.ID, "shortcut:list."); ok {
				out[id] = true
				if it.Shortcut != "" {
					t.Errorf("list row %s shows key %q, which works only in the list", it.ID, it.Shortcut)
				}
			}
		}
		return out
	}
	if got := shown(); len(got) != 0 {
		t.Fatalf("list rows show outside Home: %v", got)
	}
	ui.Post(func() {
		app.Sessions.Set([]protocol.SessionSnapshot{{
			ID: "session-1", WorkspaceID: "ws-1", Title: "Fix login", Status: protocol.SessionStatusRunning,
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-1", ToolName: "Bash"}},
		}})
		app.Home.Show(false)
	})
	ui.Settle()
	if got := shown(); got["reply"] {
		t.Errorf("list.reply shows without the detail pane its reply box is in: %v", got)
	}
	ui.Post(func() { app.Home.DetailShown.Set(true) })
	ui.Settle()
	got := shown()
	for _, id := range []string{"down", "up", "open", "approve", "approve_always", "deny", "reply", "done", "snooze", "unread", "select", "dispatch"} {
		if !got[id] {
			t.Errorf("Home's list on a permission row lacks the %s row: %v", id, got)
		}
	}
	if got["option.1"] {
		t.Errorf("a permission row offers a question's option: %v", got)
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

func TestLegacyScopedActionsStayInThePalette(t *testing.T) {
	_, app, rows := paletteRows(t)
	_, cx := rows()
	for _, b := range legacyScopedActions {
		label := b.label(cx)
		q := parsePaletteQuery(b.prefix + label)
		items := core.Untracked(cx, func() []base.CommandItem { return paletteItems(cx, app, q, func() []base.CommandItem { return nil }) })
		found := slices.ContainsFunc(base.FilterCommands(items, q.Text), func(it base.CommandItem) bool { return it.Label == label })
		if !found {
			t.Errorf("button %s's action (%q) cannot be found by %q in the command center", b.button, label, b.prefix+label)
		}
	}
}

func TestComposerCommandRows(t *testing.T) {
	_, app, rows := paletteRows(t)
	_, cx := rows()
	got := core.Untracked(cx, func() []base.CommandItem { return composerCommandItems(cx, app) })
	ids := map[string]bool{}
	for _, it := range got {
		if it.Group != locales.ShortcutGroupComposer(cx) && it.Group != locales.SavedPromptsSection(cx) {
			t.Errorf("Send's More… lists %s from group %q", it.ID, it.Group)
		}
		ids[it.ID] = true
	}
	for _, id := range []string{"composer:stash", "composer:copy-prompt-link", "composer:improve", "shortcut:session.config", "shortcut:composer.send.alternate", "shortcut:composer.paste.text"} {
		if !ids[id] {
			t.Errorf("Send's More… lacks %s: %v", id, ids)
		}
	}
}
