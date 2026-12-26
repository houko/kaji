package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestShortcutScopeOverlaps(t *testing.T) {
	const (
		G = ScopeGlobal
		N = ScopeNotEditing
		L = ScopeList
		S = ScopeSlot
		R = ScopeReview
		C = ScopeComposer
		D = ScopeDispatch
		Y = ScopeSystem
	)
	cases := []struct {
		a, b ShortcutScope
		want bool
	}{
		{G, G, true}, {G, N, true}, {G, L, true}, {G, S, true}, {G, R, true}, {G, C, true}, {G, D, true},
		{N, N, true}, {N, L, true}, {N, S, true}, {N, R, true}, {N, C, false}, {N, D, false},
		{L, L, true}, {L, S, false}, {L, R, false}, {L, C, false}, {L, D, false},
		{S, S, true}, {S, R, false}, {S, C, false}, {S, D, false},
		{R, R, true}, {R, C, false}, {R, D, false},
		{C, C, true}, {C, D, false},
		{D, D, true},
		{Y, G, true}, {Y, N, true}, {Y, L, true}, {Y, S, true}, {Y, R, true}, {Y, C, true}, {Y, D, true}, {Y, Y, true},
	}
	for _, c := range cases {
		if got := c.a.Overlaps(c.b); got != c.want {
			t.Errorf("%v overlaps %v = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := c.b.Overlaps(c.a); got != c.want {
			t.Errorf("%v overlaps %v = %v, want %v", c.b, c.a, got, c.want)
		}
	}
	if len(cases) != len(ShortcutScopes)*(len(ShortcutScopes)+1)/2 {
		t.Fatalf("the matrix covers %d pairs, want every pair of %d scopes", len(cases), len(ShortcutScopes))
	}
}

func TestShortcutScopeAllows(t *testing.T) {
	cases := []struct {
		scope ShortcutScope
		combo string
		want  bool
	}{
		{ScopeGlobal, "a", false},
		{ScopeGlobal, "e", false},
		{ScopeGlobal, "1", false},
		{ScopeGlobal, "shift+a", false},
		{ScopeGlobal, "enter", false},
		{ScopeNotEditing, "a", false},
		{ScopeComposer, "a", false},
		{ScopeDispatch, "1", false},
		{ScopeList, "a", true},
		{ScopeSlot, "1", true},
		{ScopeReview, "e", true},
		{ScopeGlobal, "mod+a", true},
		{ScopeGlobal, "alt+a", true},
		{ScopeGlobal, "ctrl+shift+1", true},
		{ScopeGlobal, "meta+k", true},
		{ScopeNotEditing, "escape", true},
		{ScopeGlobal, "f5", true},
		{ScopeGlobal, "f", false},
		{ScopeGlobal, "", true},
		{ScopeSystem, "alt+space", true},
		{ScopeSystem, "a", false},
		{ScopeSystem, "f5", false},
		{ScopeSystem, "escape", false},
		{ScopeSystem, "", true},
	}
	for _, c := range cases {
		if got := c.scope.Allows(c.combo); got != c.want {
			t.Errorf("%v allows %q = %v, want %v", c.scope, c.combo, got, c.want)
		}
	}
}

func TestShortcutConflictFollowsScopes(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	sh := &ShellUIState{app: &AppState{Scope: cx}, ShortcutOverrides: core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{})}
	cases := []struct {
		id, combo, want string
	}{
		// A composer key may reuse one that works only outside text inputs, as the composer is one.
		{"composer.stash", "escape", ""},
		{"session.interrupt", "mod+shift+s", ""},
		// A global key is live in the composer too.
		{"composer.stash", "mod+k", "command-center.toggle"},
		{"command-center.toggle", "mod+shift+s", "composer.stash"},
		{"session.interrupt", "mod+k", "command-center.toggle"},
		{"pane.chat", "MOD+ALT+2", "pane.terminal"},
		{"pane.chat", "mod+alt+1", ""},
		{"pane.chat", "", ""},
	}
	for _, c := range cases {
		if got := sh.ShortcutConflict(c.id, c.combo); got != c.want {
			t.Errorf("ShortcutConflict(%s, %q) = %q, want %q", c.id, c.combo, got, c.want)
		}
	}
	// An override moves the conflict with the key.
	sh.SetShortcut("theme.cycle", "mod+alt+j")
	if got := sh.ShortcutConflict("search.chats", "mod+alt+j"); got != "theme.cycle" {
		t.Fatalf("conflict with a rebound key = %q, want theme.cycle", got)
	}
}

func TestShortcutActionsKeepGroupsTogether(t *testing.T) {
	// Areas register their actions in files of their own; the joined list still shows each group in one run, in the groups' order.
	var seen []string
	for _, a := range ShortcutActions {
		if len(seen) == 0 || seen[len(seen)-1] != a.Group {
			if slices.Contains(seen, a.Group) {
				t.Fatalf("group %s is split around %s", a.Group, a.ID)
			}
			seen = append(seen, a.Group)
		}
	}
	if !slices.Equal(seen, shortcutGroupOrder) {
		t.Fatalf("groups run %v, want %v", seen, shortcutGroupOrder)
	}
	for _, id := range []string{"pane.find", "pane.chat", "pane.scripts"} {
		if a, ok := ShortcutActionByID(id); !ok || a.Run == nil {
			t.Fatalf("%s is not registered with its handler by shortcuts_panes.go", id)
		}
	}
}

func TestSessionConfigOpensInAWorkspace(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	app := &AppState{Scope: cx, ActiveNav: core.NewSignal(cx, NavHome), SelectedWorkspaceID: core.NewSignal(cx, "ws-1"), Chat: &ChatUXState{ConfigOpen: core.NewSignal(cx, false)}}
	a, ok := ShortcutActionByID("session.config")
	if !ok || a.Default != "mod+shift+m" || a.Scope != ScopeGlobal {
		t.Fatalf("session.config = %+v", a)
	}
	if a.Run(app) || app.Chat.ConfigOpen.GetUntracked() {
		t.Fatal("session.config opened the composer's configuration outside a workspace")
	}
	app.ActiveNav.Set(NavWorkspace)
	if !a.Run(app) || !app.Chat.ConfigOpen.GetUntracked() {
		t.Fatal("session.config did not open the composer's configuration in the workspace")
	}
}
