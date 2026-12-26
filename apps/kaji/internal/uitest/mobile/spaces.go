//go:build !js

package mobile

import (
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

// spacesSeed is a workspace of the Spaces page with the one session it stands for.
type spacesSeed struct {
	id, project, title, branch, provider string
	status                               string // permission, question, failed, limit, ready, working or idle
	add, del                             int
	age                                  time.Duration
	edit                                 func(*protocol.Workspace)
}

var spacesSeeds = []spacesSeed{
	{id: "fix", project: "kaji", title: "fix-auth-401", branch: "fix/auth-401", provider: "claude", status: "permission", add: 84, del: 12, age: 2 * time.Minute, edit: func(w *protocol.Workspace) { w.Pinned = true }},
	{id: "relay", project: "kaji", title: "relay-reconnect", branch: "fix/relay-backoff", provider: "claude", status: "ready", add: 128, del: 41, age: 6 * time.Minute},
	{id: "search", project: "kaji", title: "terminal-search", branch: "feat/terminal-search", provider: "claude", status: "working", add: 302, del: 9},
	{id: "search-ui", project: "kaji", title: "Highlight matches in the scrollback while the search field has the focus", branch: "feat/terminal-search-highlight-scrollback", provider: "codex", status: "working", add: 1024, del: 512, edit: func(w *protocol.Workspace) { w.ParentWorkspaceID = "search" }},
	{id: "search-perf", project: "kaji", title: "search-perf", branch: "perf/search-index", provider: "gemini", status: "limit", age: 40 * time.Minute, edit: func(w *protocol.Workspace) { w.ParentWorkspaceID = "search" }},
	{id: "main", project: "kaji", title: "main", branch: "main", provider: "codex", status: "idle", age: 48 * time.Hour},
	{id: "pages", project: "billing", title: "api-pagination", branch: "feat/cursor-pages", provider: "codex", status: "question", add: 57, del: 3, age: 11 * time.Minute, edit: func(w *protocol.Workspace) { w.LabelIDs = []string{"backend", "customer"} }},
	{id: "invoice", project: "billing", title: "invoice-csv", branch: "feat/invoice-csv", provider: "junie", status: "working", add: 211, edit: func(w *protocol.Workspace) { w.Comment, w.Color = "Finance needs this before the month closes", "sky" }},
	{id: "docs", project: "site", title: "docs-pairing", branch: "docs/pairing", provider: "opencode", status: "ready", add: 46, del: 88, age: time.Hour, edit: func(w *protocol.Workspace) { w.Muted = true }},
	{id: "vite", project: "site", title: "upgrade-vite", branch: "chore/vite", provider: "claude", status: "failed", add: 19, del: 19, age: 3 * time.Hour},
}

// startSpaces opens the phone on the Spaces page of a computer named name with spacesSeeds on it.
func startSpaces(t *testing.T, name string, storage map[string]string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	var clock func() time.Time
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock = cx.Now
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(storage))
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-empty-new", 8*time.Second)
	// The host's first lists would replace the ones set here; they arrive with its providers.
	fixture.WaitState(t, app, 8*time.Second, func() bool { return len(st.Providers.GetUntracked()) > 0 })
	app.Settle()
	seedSpaces(app, st, clock, name)
	return app, st
}

// seedSpaces fills an app with spacesSeeds on a computer named name.
func seedSpaces(app *nsgotest.App, st *state.AppState, clock func() time.Time, name string) {
	app.Post(func() {
		now := clock()
		var workspaces []protocol.Workspace
		var sessions []protocol.SessionSnapshot
		for _, s := range spacesSeeds {
			at := now.Add(-s.age)
			w := protocol.Workspace{ID: s.id, ProjectID: s.project, Title: s.title, Branch: s.branch, Cwd: "/work/" + s.project, Kind: protocol.WorkspaceKindWorktree, CreatedAt: at, UpdatedAt: at, CheckoutStatus: &protocol.CheckoutStatus{IsGitRepo: true, Branch: s.branch, Additions: s.add, Deletions: s.del}}
			if s.edit != nil {
				s.edit(&w)
			}
			a := protocol.SessionSnapshot{ID: "session-" + s.id, WorkspaceID: s.id, ProjectID: s.project, Provider: s.provider, Title: s.title, Status: protocol.SessionStatusIdle, CreatedAt: at, UpdatedAt: at}
			switch s.status {
			case "permission":
				a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p-" + s.id}}
			case "question":
				a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q-" + s.id}}
			case "failed":
				a.Status, a.AttentionRequired, a.AttentionReason = protocol.SessionStatusError, true, protocol.AttentionError
			case "limit":
				reset := now.Add(time.Hour)
				a.Status, a.UsageLimit = protocol.SessionStatusError, &protocol.SessionUsageLimit{ResetAt: &reset, AutoResume: true}
			case "ready":
				a.AttentionRequired, a.AttentionReason = true, protocol.AttentionFinished
			case "working":
				a.Status = protocol.SessionStatusRunning
			}
			if a.AttentionRequired {
				a.AttentionTimestamp = &at
			}
			workspaces, sessions = append(workspaces, w), append(sessions, a)
		}
		hosts := st.Hosts.GetUntracked()
		renamed := make([]state.HostEntry, len(hosts))
		copy(renamed, hosts)
		for i := range renamed {
			if renamed[i].ID == st.ActiveHostID.GetUntracked() {
				renamed[i].Name = name
			}
		}
		st.Hosts.Set(renamed)
		st.Labels.Set([]protocol.WorkspaceLabel{{ID: "backend", Name: "backend", Color: "emerald"}, {ID: "customer", Name: "customer request", Color: "orange"}})
		st.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}, {ID: "site", Name: "kaji-site"}})
		st.Sessions.Set(sessions)
		st.Workspaces.Set(workspaces)
	})
	app.WaitFor("id:ws-row-fix", 3*time.Second)
	app.Settle()
}

// MobileSpaces covers the phone's Spaces page: the workspaces by project under the pinned ones, each with what it waits on; sections and nested workspaces that fold; a label that filters the list and clears; the filter field; selecting rows from their menu; grouping by status; and targets that fit a finger and a narrow screen.
func MobileSpaces(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	row := func(id string) string { return "id:ws-row-" + id }
	top := func(id string) core.Points { return app.Find("id:" + id).WindowFrame().Origin.Y }
	app.Screenshot("spaces/list")

	// 1. Pinned comes first, then the projects from the one with the most urgent workspace on, and the status words name only what waits on the user.
	for _, pair := range [][2]string{{"sidebar-group-pinned", "sidebar-group-project:billing"}, {"sidebar-group-project:billing", "sidebar-group-project:kaji"}, {"sidebar-group-project:kaji", "sidebar-group-project:site"}} {
		if top(pair[0]) >= top(pair[1]) {
			t.Fatalf("%s is not above %s", pair[0], pair[1])
		}
	}
	for id, word := range map[string]string{"fix": "Approval", "pages": "Question", "vite": "Failed", "search": "Working"} {
		app.WaitFor(row(id)+" >> text:"+word, 2*time.Second)
	}
	app.WaitFor(row("relay")+" >> text:+128", 2*time.Second)
	app.WaitFor(row("relay")+" >> text:−41", 2*time.Second)

	// 2. Nothing is clipped at either width and every control takes a finger.
	for _, width := range []core.Points{320, 390} {
		app.Resize(width, 844)
		app.Settle()
		for _, sel := range []string{"id:sidebar-search", "id:sidebar-options", "id:open-settings", "id:compose-key", "id:spaces-view-all", "id:sidebar-section-project:kaji", "id:spaces-new-kaji", row("fix"), row("search-ui"), "id:ws-tree-toggle-search", "id:ws-label-pages-backend", "id:ws-label-pages-customer"} {
			if f := app.Find(sel).WindowFrame(); f.Size.Width < 44 || f.Size.Height < 44 || f.Origin.X < 0 || f.Origin.X+f.Size.Width > width+.5 {
				t.Fatalf("%s is clipped or too small at %v: %v", sel, width, f)
			}
		}
	}

	// 3. A section and a parent workspace fold and open again.
	app.Press("id:sidebar-section-project:billing")
	app.WaitForGone(row("pages"), 2*time.Second)
	app.WaitFor("id:sidebar-section-project:billing >> text:2", 2*time.Second)
	app.Press("id:sidebar-section-project:billing")
	app.WaitFor(row("pages"), 2*time.Second)
	app.Press("id:ws-tree-toggle-search")
	app.WaitForGone(row("search-ui"), 2*time.Second)
	app.WaitFor(row("search"), 2*time.Second)
	app.Press("id:ws-tree-toggle-search")
	app.WaitFor(row("search-ui"), 2*time.Second)

	// 4. A row's label filters the list and the line over it clears the filter.
	app.Press("id:ws-label-pages-backend")
	app.WaitFor("id:sidebar-label-filter >> text:backend", 2*time.Second)
	app.WaitForGone(row("fix"), 2*time.Second)
	app.WaitFor(row("pages"), 2*time.Second)
	app.Press("id:sidebar-label-filter-clear")
	app.WaitFor(row("fix"), 2*time.Second)

	// 5. The filter field narrows by title and its close gives the list back.
	app.Press("id:sidebar-search")
	app.WaitFor("id:sidebar-filter", 2*time.Second)
	app.Type("id:sidebar-filter", "invoice")
	app.WaitForGone(row("fix"), 2*time.Second)
	app.WaitFor(row("invoice"), 2*time.Second)
	app.Type("id:sidebar-filter", "nothing like it")
	app.WaitFor("text:No matches", 2*time.Second)
	app.Press("id:sidebar-filter-close")
	app.WaitForGone("id:sidebar-filter", 2*time.Second)
	app.WaitFor(row("fix"), 2*time.Second)

	// 6. Select in a row's menu starts choosing rows, which a tap then adds. The menu has no command for the windows and tabs a phone does not have.
	app.Post(func() { st.OpenWorkspaceTabs.Set([]string{"relay", "fix"}) })
	if fixture.Headless() {
		app.LongPress(row("fix"))
	} else {
		app.RightClick(row("fix"))
	}
	app.WaitFor("id:ws-menu-more-fix", 3*time.Second)
	app.Press("id:ws-menu-more-fix")
	app.WaitFor("id:ws-menu-select-fix", 3*time.Second)
	for _, sel := range []string{"id:ws-menu-tab-fix", "text:Open in new window"} {
		if app.Exists(sel) {
			t.Errorf("the menu offers %s", sel)
		}
	}
	app.Press("id:ws-menu-select-fix")
	app.WaitFor("id:ws-picked-fix", 3*time.Second)
	app.WaitForGone("id:ws-menu-select-fix", 3*time.Second)
	app.Press(row("relay"))
	app.WaitFor("id:sidebar-selection-bar >> text:2 selected", 3*time.Second)
	app.Settle()
	for id, chosen := range map[string]bool{"fix": true, "relay": true, "pages": false} {
		if app.Find(row(id)).Props.Selected != chosen {
			t.Errorf("%s says it is chosen: %v", id, !chosen)
		}
	}
	app.Screenshot("spaces/selecting")
	app.Press("id:btn-selection-clear")
	app.WaitForGone("id:sidebar-selection-bar", 3*time.Second)
	if app.Find(row("fix")).Props.Selected {
		t.Error("a row that is no longer chosen says it is")
	}

	// 7. The list can follow the status instead, as Home does.
	fixture.SidebarOption(app, "sidebar-group-status")
	app.WaitFor("id:sidebar-group-inbox:"+state.InboxNeedsYou+" >> "+row("pages"), 3*time.Second)
	fixture.SidebarOption(app, "sidebar-group-project")
	app.WaitFor("id:sidebar-group-project:billing >> "+row("pages"), 3*time.Second)

	// 8. While the host does not answer the list stays, and what needs the host is off.
	app.Post(func() { st.ConnStatus.Set("disconnected") })
	app.WaitFor("id:phone-offline", 3*time.Second)
	app.WaitFor(row("fix"), 2*time.Second)
}
