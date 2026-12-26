package modals

import (
	"bytes"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEmptyQuerySections(t *testing.T) {
	ui, app, rows := paletteRows(t)
	_, cx := rows()
	now := time.Now()
	question := protocol.SessionQuestionRequest{ID: "q-1", SessionID: "session-3", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which cursor?"}}}
	ui.Post(func() {
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Demo"}, {ID: "ws-2", Title: "Auth"}, {ID: "ws-3", Title: "Pagination"}, {ID: "ws-4", Title: "Docs"}})
		app.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "session-1", WorkspaceID: "ws-1", Title: "Fix login"},
			{ID: "session-2", WorkspaceID: "ws-2", Title: "Auth", UpdatedAt: now, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-2", ToolName: "Bash", Command: "go test ./..."}}},
			{ID: "session-3", WorkspaceID: "ws-3", Title: "Pagination", UpdatedAt: now.Add(-time.Hour), PendingQuestions: []protocol.SessionQuestionRequest{question}},
			{ID: "session-4", WorkspaceID: "ws-4", Title: "Write the docs"},
		})
		app.SelectedSessionID.Set("session-4")
	})
	ui.Settle()
	// session-1 shows now, which leaves session-4 the recent one.
	ui.Post(func() { app.SelectedSessionID.Set("session-1") })
	ui.Settle()

	items := core.Untracked(cx, func() []base.CommandItem { return triageItems(cx, app, paletteNeeds(app)) })
	var groups []string
	for _, it := range items {
		if len(groups) == 0 || groups[len(groups)-1] != it.Group {
			groups = append(groups, it.Group)
		}
	}
	if want := []string{locales.InboxNeedsYou(cx), locales.PaletteRecent(cx), locales.ShellGroupActions(cx)}; !slices.Equal(groups, want) {
		t.Fatalf("empty query sections %q, want %q", groups, want)
	}

	// Needs you ranks the permission before the question, numbered for the digits, each with what it waits on.
	var needs []base.CommandItem
	for _, it := range items {
		if strings.HasPrefix(it.ID, "needs:") {
			needs = append(needs, it)
		}
	}
	if len(needs) != 2 || needs[0].ID != "needs:ws-2" || needs[1].ID != "needs:ws-3" {
		t.Fatalf("Needs you rows %+v, want ws-2 then ws-3", needs)
	}
	for i, want := range []struct{ key, summary string }{{"1", "go test ./..."}, {"2", "Which cursor?"}} {
		if needs[i].Shortcut != want.key || needs[i].Description != want.summary {
			t.Errorf("Needs you row %d shows key %q and %q, want %q and %q", i, needs[i].Shortcut, needs[i].Description, want.key, want.summary)
		}
	}

	// Recent lists the session shown before, not the one on screen nor a workspace Needs you lists.
	var recent []string
	for _, it := range items {
		if strings.HasPrefix(it.ID, "recent:") {
			recent = append(recent, it.ID)
			if it.Label != "Docs" || it.Description != "Write the docs" {
				t.Errorf("recent row %+v, want the workspace over its session", it)
			}
		}
	}
	if !slices.Equal(recent, []string{"recent:session-4"}) {
		t.Errorf("Recent rows %v, want session-4's", recent)
	}

	// The actions are the verbs that apply, in their order, each with its key unless the key works only where the palette took the focus from.
	var verbs []string
	for _, it := range items {
		if id, ok := strings.CutPrefix(it.ID, "verb:"); ok {
			verbs = append(verbs, id)
			a, isAction := state.ShortcutActionByID(id)
			if !isAction {
				continue
			}
			want := ""
			if !a.Scope.Focused() {
				want = core.Untracked(cx, func() string { return app.Shell.ShortcutCombo(id) })
			}
			if it.Shortcut != want {
				t.Errorf("action %s shows key %q, want %q", id, it.Shortcut, want)
			}
		}
	}
	for _, id := range []string{"workspace.navigate.next_attention", "workspace.done_next", "snooze", "pane.review.toggle", "workspace.new"} {
		if !slices.Contains(verbs, id) {
			t.Errorf("the actions %v lack %s", verbs, id)
		}
	}
	if slices.Contains(verbs, "attention.approve") || slices.Contains(verbs, "session.interrupt") {
		t.Errorf("the actions %v offer approving or stopping a session that neither waits nor runs", verbs)
	}
	if i, j := slices.Index(verbs, "workspace.navigate.next_attention"), slices.Index(verbs, "workspace.new"); i > j {
		t.Errorf("the actions %v are out of order", verbs)
	}

	// Approve and Deny join while the slot's card is a permission of the session on screen, and Ship, whose step would be that same answer, leaves.
	ui.Post(func() {
		app.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true, Branch: "fix", Dirty: true})
		sessions := slices.Clone(app.Sessions.GetUntracked())
		sessions[0].PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p-2", SessionID: "session-1", ToolName: "Edit"}}
		app.Sessions.Set(sessions)
	})
	ui.Settle()
	items = core.Untracked(cx, func() []base.CommandItem { return triageItems(cx, app, paletteNeeds(app)) })
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if !slices.Contains(ids, "verb:attention.approve") || !slices.Contains(ids, "verb:attention.deny") {
		t.Errorf("rows %v lack Approve and Deny for the permission on show", ids)
	}
	if slices.Contains(ids, "verb:ship.primary") {
		t.Errorf("rows %v offer the answer a second time as Ship", ids)
	}
	if !slices.Contains(ids, "needs:ws-1") {
		t.Errorf("rows %v lack the open workspace that now waits", ids)
	}

	// Approve and Deny show the keys the palette binds for them, following a rebind.
	keyOf := func(id string) string {
		items := core.Untracked(cx, func() []base.CommandItem { return triageItems(cx, app, paletteNeeds(app)) })
		i := slices.IndexFunc(items, func(it base.CommandItem) bool { return it.ID == "verb:"+id })
		if i < 0 {
			t.Fatalf("rows %v lack %s", items, id)
		}
		return items[i].Shortcut
	}
	if a, d := keyOf("attention.approve"), keyOf("attention.deny"); a != "a" || d != "d" {
		t.Errorf("Approve and Deny show keys %q and %q, want a and d", a, d)
	}
	ui.Post(func() { app.Shell.SetShortcut("attention.approve", "y") })
	ui.Settle()
	if a := keyOf("attention.approve"); a != "y" {
		t.Errorf("Approve shows key %q after its rebind to y", a)
	}
}

// TestPaletteApproveAndDenyKeys: while the query is empty, the keys Approve and Deny show perform them from the palette, which closes; once the query holds text they are typed.
func TestPaletteApproveAndDenyKeys(t *testing.T) {
	ui, app, ran := startSlotPalette(t, map[string]string{"attention.approve": "y"})
	open := func() {
		ui.Post(func() { app.CommandOpen.Set(true) })
		ui.WaitFor("id:command-center-palette", 3*time.Second)
	}

	// Text first: the keys are typed and perform nothing.
	open()
	ui.Type("id:command-center-palette >> role:textbox", "dy")
	ui.WaitUntil(3*time.Second, func() bool { return ui.Find("id:command-center-palette >> role:textbox").Text == "dy" })
	if len(*ran) != 0 {
		t.Fatalf("typing ran %v", *ran)
	}
	ui.Key("escape")
	ui.WaitUntil(3*time.Second, func() bool { return ui.Find("id:command-center-palette >> role:textbox").Text == "" })

	// The empty query: the rows show the keys, and each key performs its row and closes the palette.
	ui.WaitFor("id:command-center-palette >> role:option >> text:/^Approve$/", 3*time.Second)
	ui.WaitFor("id:command-center-palette >> role:option >> text:/^(?i)y$/", 3*time.Second)
	ui.WaitFor("id:command-center-palette >> role:option >> text:/^(?i)d$/", 3*time.Second)
	ui.Key("y")
	ui.WaitForGone("id:command-center-palette", 3*time.Second)
	open()
	ui.Key("d")
	ui.WaitForGone("id:command-center-palette", 3*time.Second)
	if !slices.Equal(*ran, []string{"attention.approve", "attention.deny"}) {
		t.Fatalf("the keys ran %v, want Approve then Deny", *ran)
	}
}

// TestPaletteSlotKeysLeaveThePaletteItsKeys: Approve and Deny rebound to a key the palette takes itself, a move or a search prefix, keep that key's job in the palette and show no key there.
func TestPaletteSlotKeysLeaveThePaletteItsKeys(t *testing.T) {
	ui, app, ran := startSlotPalette(t, map[string]string{"attention.approve": "down", "attention.deny": ","})
	ui.Post(func() { app.CommandOpen.Set(true) })
	ui.WaitFor("id:command-center-palette >> role:option >> text:/^Approve$/", 3*time.Second)
	items := core.Untracked(app.Scope, func() []base.CommandItem { return triageItems(app.Scope, app, paletteNeeds(app)) })
	for _, it := range items {
		if (it.ID == "verb:attention.approve" || it.ID == "verb:attention.deny") && it.Shortcut != "" {
			t.Errorf("%s shows key %q, which the palette takes", it.ID, it.Shortcut)
		}
	}
	ui.Key("down")
	ui.Key(",")
	ui.WaitUntil(3*time.Second, func() bool { return ui.Find("id:command-center-palette >> role:textbox").Text == "," })
	if len(*ran) != 0 {
		t.Fatalf("the palette's keys ran %v", *ran)
	}
}

// startSlotPalette runs the command center over a workspace whose session asks for a permission, with keys rebinding actions; it returns the actions run asked for.
func startSlotPalette(t *testing.T, keys map[string]string) (*nsgotest.App, *state.AppState, *[]string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()
	var app *state.AppState
	ran := new([]string)
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return commandCenter(cx, app, func(id string) bool { *ran = append(*ran, id); return true })
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, HardwareKeyboard: true}))
	ui.Post(func() {
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Demo"}})
		app.SelectedWorkspaceID.Set("ws-1")
		app.ActiveNav.Set(state.NavWorkspace)
		app.Sessions.Set([]protocol.SessionSnapshot{{
			ID: "session-1", WorkspaceID: "ws-1", Title: "Fix login",
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-1", ToolName: "Bash"}},
		}})
		app.SelectedSessionID.Set("session-1")
		for id, combo := range keys {
			app.Shell.SetShortcut(id, combo)
		}
	})
	ui.Settle()
	return ui, app, ran
}

func TestSettingRows(t *testing.T) {
	_, _, rows := paletteRows(t)
	_, cx := rows()
	items := core.Untracked(cx, func() []base.CommandItem { return settingItems(cx, func(string) bool { return true }) })
	ids := map[string]base.CommandItem{}
	for _, it := range items {
		ids[it.ID] = it
	}
	for _, sec := range state.SettingsSections {
		if _, ok := ids["setting:"+sec.ID]; !ok {
			t.Errorf("section %s has no row", sec.ID)
		}
	}
	for _, e := range state.SettingsIndex {
		if _, ok := ids["setting:"+e.ID]; !ok {
			t.Errorf("setting %s has no row", e.ID)
		}
	}
	review := ids["setting:auto-review.model"]
	if review.Description != locales.SettingsGroupSessions(cx)+" › "+locales.SettingsModels(cx) {
		t.Errorf("the reviewer model's row says %q, want its group and section", review.Description)
	}
	if got := base.FilterCommands(items, "auto review model"); len(got) == 0 || got[0].ID != "setting:auto-review.model" {
		t.Errorf(`",auto review model" finds %+v first, want the reviewer model`, got)
	}
}

func TestPrefixedSearches(t *testing.T) {
	ui, app, rows := paletteRows(t)
	_, cx := rows()
	ui.Post(func() {
		app.Labels.Set([]protocol.WorkspaceLabel{{ID: "l-bug", Name: "Bug"}})
		app.Workspaces.Set([]protocol.Workspace{
			{ID: "ws-1", Title: "Demo", LabelIDs: []string{"l-bug"}},
			{ID: "ws-2", Title: "Ship docs"},
			{ID: "ws-old", Title: "Old ship", Archived: true},
		})
		app.RemoteWorkspaces.Set([]state.HostWorkspace{{HostID: "h-studio", HostName: "Studio", Workspace: protocol.Workspace{ID: "ws-r", Title: "Remote"}}})
	})
	ui.Settle()
	search := func(query string) []string {
		q := parsePaletteQuery(query)
		items := core.Untracked(cx, func() []base.CommandItem { return paletteItems(cx, app, q, func() []base.CommandItem { return nil }) })
		var out []string
		for _, it := range base.FilterCommands(items, q.Text) {
			out = append(out, it.ID)
		}
		return out
	}
	// ">" leaves out the workspaces and sessions a plain search finds.
	if got := search(">ship"); slices.Contains(got, "ws:ws-2") || !slices.Contains(got, "shortcut:ship.primary") {
		t.Errorf(">ship finds %v, want the Ship action without the workspace", got)
	}
	if got := search("ship"); !slices.Contains(got, "ws:ws-2") {
		t.Errorf("ship finds %v, want the workspace too", got)
	}
	if got := search("@fix"); !slices.Equal(got, []string{"session:session-1"}) {
		t.Errorf("@fix finds %v, want the session alone", got)
	}
	if got := search("is:archived"); !slices.Equal(got, []string{"archived:ws-old"}) {
		t.Errorf("is:archived finds %v, want the archived workspace alone", got)
	}
	if got := search("label:bug"); !slices.Equal(got, []string{"ws:ws-1"}) {
		t.Errorf("label:bug finds %v, want the labeled workspace", got)
	}
	if got := search("host:stud"); !slices.Equal(got, []string{"hostws:h-studio/ws-r"}) {
		t.Errorf("host:stud finds %v, want the other host's workspace", got)
	}
	if got := search("host:" + strings.ToLower(core.Untracked(cx, app.ActiveHostName))); !slices.Contains(got, "ws:ws-2") || slices.Contains(got, "hostws:h-studio/ws-r") {
		t.Errorf("host: of the active host finds %v, want its workspaces alone", got)
	}
	if got := search("#login"); !slices.Contains(got, "forge:issue:12") {
		t.Errorf("#login finds %v, want the issue", got)
	}
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestCommandCenterRowRecycling verifies that switching between triage rows
// (Needs you digit badges + leading attention icons + trailing host labels) and
// filtered search rows updates cells in place without List view-churn warnings.
func TestCommandCenterRowRecycling(t *testing.T) {
	var logs syncLogBuffer
	oldWriter := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldWriter)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "ws://" + l.Addr().String() + "/ws"
	_ = l.Close()

	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return commandCenter(cx, app, func(string) bool { return true })
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop, HardwareKeyboard: true}))

	now := time.Now()
	workspaces := []protocol.Workspace{
		{ID: "ws-needs-1", Title: "Deploy", Branch: "release/v1"},
		{ID: "ws-needs-2", Title: "Storage", Branch: "feat/storage"},
	}
	for i := range 24 {
		workspaces = append(workspaces, protocol.Workspace{
			ID:     fmt.Sprintf("ws-auth-%d", i),
			Title:  fmt.Sprintf("Auth workspace %d", i),
			Branch: fmt.Sprintf("feat/auth-%d", i),
		})
	}
	sessions := []protocol.SessionSnapshot{
		{
			ID: "session-needs-1", WorkspaceID: "ws-needs-1", Title: "Deploy", UpdatedAt: now,
			PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-needs-1", ToolName: "Bash", Command: "make deploy"}},
		},
		{
			ID: "session-needs-2", WorkspaceID: "ws-needs-2", Title: "Storage", UpdatedAt: now.Add(-time.Minute),
			PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q-1", SessionID: "session-needs-2", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which bucket?"}}}},
		},
	}
	ui.Post(func() {
		app.Workspaces.Set(workspaces)
		app.Sessions.Set(sessions)
		app.SelectedWorkspaceID.Set("ws-auth-0")
		app.ActiveNav.Set(state.NavWorkspace)
		app.CommandOpen.Set(true)
	})
	ui.Settle()

	ui.WaitFor("id:cc-needs-1 >> text:Deploy", 3*time.Second)
	ui.WaitFor("id:cc-needs-1 >> text:make deploy", 3*time.Second)
	ui.WaitFor("id:cc-needs-2 >> text:Storage", 3*time.Second)
	ui.WaitFor("id:cc-needs-2 >> text:Which bucket?", 3*time.Second)

	for _, q := range []string{"auth", "auth 1", "auth 2", "deploy"} {
		ui.Clear("id:command-center-palette >> role:textbox")
		ui.Type("id:command-center-palette >> role:textbox", q)
		ui.Settle()
	}
	ui.WaitForGone("id:cc-needs-1", 3*time.Second)

	ui.Clear("id:command-center-palette >> role:textbox")
	ui.Settle()
	ui.WaitFor("id:cc-needs-1 >> text:Deploy", 3*time.Second)
	ui.WaitFor("id:cc-needs-2 >> text:Storage", 3*time.Second)

	if got := logs.String(); strings.Contains(got, "views while reusing") {
		t.Fatalf("unexpected List view-churn warning during command center filtering:\n%s", got)
	}
}
