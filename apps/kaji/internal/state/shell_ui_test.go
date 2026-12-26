package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComboFromKeyEvent(t *testing.T) {
	cases := []struct {
		ev    core.KeyEvent
		apple bool
		want  string
	}{
		{core.KeyEvent{Key: "k", Modifiers: core.Modifiers{Platform: true}}, true, "mod+k"},
		{core.KeyEvent{Key: "K", Modifiers: core.Modifiers{Platform: true, Shift: true}}, true, "mod+shift+k"},
		{core.KeyEvent{Key: "t", Modifiers: core.Modifiers{Control: true, Alt: true}}, false, "mod+alt+t"},
		{core.KeyEvent{Key: "t", Modifiers: core.Modifiers{Control: true}}, true, "ctrl+t"},
		{core.KeyEvent{Key: "escape"}, true, "escape"},
		{core.KeyEvent{Key: "shift", Modifiers: core.Modifiers{Shift: true}}, true, ""},
		{core.KeyEvent{Key: "meta", Modifiers: core.Modifiers{Platform: true}}, true, ""},
	}
	for _, c := range cases {
		if got := ComboFromKeyEvent(c.ev, c.apple); got != c.want {
			t.Errorf("ComboFromKeyEvent(%+v, %v) = %q, want %q", c.ev, c.apple, got, c.want)
		}
	}
}

func TestShortcutActionsAreUnique(t *testing.T) {
	// The areas' slices are joined into ShortcutActions; an ID may be registered once, and two defaults may match only where they never take the same press: scopes that do not overlap, or the list actions of different lists.
	ids := map[string]bool{}
	for i, a := range ShortcutActions {
		if ids[a.ID] {
			t.Fatalf("duplicate action %s", a.ID)
		}
		ids[a.ID] = true
		if !a.Scope.Allows(a.Default) {
			t.Errorf("%s defaults to %q, which needs a modifier in its scope", a.ID, a.Default)
		}
		for _, b := range ShortcutActions[i+1:] {
			if a.Default != "" && a.Default == b.Default && a.SharesKeysWith(b) {
				t.Errorf("%s and %s share default %s", a.ID, b.ID, a.Default)
			}
		}
	}
	if want := len(coreShortcuts) + len(composerShortcuts) + len(navShortcuts) + len(paneShortcuts) + len(shipShortcuts) + len(attentionShortcuts) + len(reviewShortcuts) + len(listShortcuts) + len(dispatchShortcuts) + len(systemShortcuts) + len(chatShortcuts); len(ShortcutActions) != want {
		t.Fatalf("ShortcutActions has %d actions, the areas register %d", len(ShortcutActions), want)
	}
}

func TestSideOf(t *testing.T) {
	ids := []string{"a", "b", "c", "d"}
	check := func(side string, want ...string) {
		t.Helper()
		got := sideOf(ids, "b", side)
		if len(got) != len(want) {
			t.Fatalf("%s: got %v want %v", side, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v want %v", side, got, want)
			}
		}
	}
	check("left", "a")
	check("right", "c", "d")
	check("others", "a", "c", "d")
	if sideOf(ids, "zz", "others") != nil {
		t.Fatal("unknown tab closes nothing")
	}
}

func TestWorkspaceArchiveRisk(t *testing.T) {
	wt := protocol.Workspace{Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Dirty: true, Additions: 3, Deletions: 1, Ahead: 2}}
	r := WorkspaceArchiveRisk(wt)
	if !r.Risky() || !r.Uncommitted || r.Additions != 3 || r.Deletions != 1 || r.Unpushed != 2 {
		t.Fatalf("worktree risk wrong: %+v", r)
	}
	clean := protocol.Workspace{Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{}}
	if WorkspaceArchiveRisk(clean).Risky() {
		t.Fatal("clean worktree is not risky")
	}
	dir := protocol.Workspace{Kind: protocol.WorkspaceKindDirectory, CheckoutStatus: &protocol.CheckoutStatus{Dirty: true, Ahead: 4}}
	if WorkspaceArchiveRisk(dir).Risky() {
		t.Fatal("archiving a directory workspace removes nothing from disk")
	}
}

func TestIsSuggestionPreselected(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	recent := now.Add(-48 * time.Hour).Format(time.RFC3339)
	old := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	if !IsSuggestionPreselected(protocol.ProjectSuggestion{SessionCount: 3, LastActivityAt: recent}, now) {
		t.Fatal("3 recent sessions preselect")
	}
	if IsSuggestionPreselected(protocol.ProjectSuggestion{SessionCount: 2, LastActivityAt: recent}, now) {
		t.Fatal("2 sessions do not preselect")
	}
	if IsSuggestionPreselected(protocol.ProjectSuggestion{SessionCount: 9, LastActivityAt: old}, now) {
		t.Fatal("old activity does not preselect")
	}
}

func TestRepoFolderAndHostPath(t *testing.T) {
	for in, want := range map[string]string{
		"owner/app":                        "app",
		"https://github.com/owner/app.git": "app",
		"git@github.com:owner/tool.git":    "tool",
		"owner/app/":                       "app",
	} {
		if got := RepoFolderName(in); got != want {
			t.Errorf("RepoFolderName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := JoinHostPath("/home/dev/src/", "app"); got != "/home/dev/src/app" {
		t.Errorf("unix join: %s", got)
	}
	if got := JoinHostPath(`C:\src`, "app"); got != `C:\src\app` {
		t.Errorf("windows join: %s", got)
	}
}

func TestResumeCommand(t *testing.T) {
	a := protocol.SessionSnapshot{Provider: "codex", Persistence: &protocol.SessionPersistenceHandle{ProviderSessionID: "abc"}}
	if got := ResumeCommand(a); got != "codex resume abc" {
		t.Fatalf("codex: %q", got)
	}
	a.Provider = "claude"
	if got := ResumeCommand(a); got != "claude --resume abc" {
		t.Fatalf("claude: %q", got)
	}
	a.Provider = protocol.EveryAPIClaudeProviderID
	if got := ResumeCommand(a); got != "everyapi use claude -- --resume abc" {
		t.Fatalf("everyapi-claude: %q", got)
	}
	a.Provider = protocol.EveryAPICodexProviderID
	if got := ResumeCommand(a); got != "everyapi use codex -- resume abc" {
		t.Fatalf("everyapi-codex: %q", got)
	}
	a.Persistence = nil
	if ResumeCommand(a) != "" {
		t.Fatal("no session, no command")
	}
}

func TestFileMatchRank(t *testing.T) {
	if fileMatchRank("pkg/main.go", "main") != 0 || fileMatchRank("pkg/domain.go", "main") != 1 || fileMatchRank("main/x.go", "main") != 2 {
		t.Fatal("rank order wrong")
	}
}

func TestSharesKeysWith(t *testing.T) {
	home := ShortcutAction{ID: "home", Scope: ScopeList, Lists: ListHome}
	side := ShortcutAction{ID: "side", Scope: ScopeList, Lists: ListSidebar}
	both := ShortcutAction{ID: "both", Scope: ScopeList, Lists: ListHome | ListSidebar}
	global := ShortcutAction{ID: "global", Scope: ScopeGlobal}
	review := ShortcutAction{ID: "review", Scope: ScopeReview}
	cases := []struct {
		a, b ShortcutAction
		want bool
	}{
		{home, side, false},
		{home, both, true},
		{side, both, true},
		{home, global, true},
		{home, review, false},
	}
	for _, c := range cases {
		if got := c.a.SharesKeysWith(c.b); got != c.want {
			t.Errorf("%s shares keys with %s = %v, want %v", c.a.ID, c.b.ID, got, c.want)
		}
		if got := c.b.SharesKeysWith(c.a); got != c.want {
			t.Errorf("%s shares keys with %s = %v, want %v", c.b.ID, c.a.ID, got, c.want)
		}
	}
}
