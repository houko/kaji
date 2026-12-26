//go:build !js

package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStoredRulesReachEverySession(t *testing.T) {
	m, st := newTestManager(t)
	dirs := map[string]string{}
	for _, p := range []string{"shop", "blog"} {
		dir := t.TempDir()
		dirs["ws-"+p] = dir
		if _, err := st.SaveProject(protocol.Project{ID: p, Name: p, Path: dir}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-" + p, ProjectID: p, Cwd: dir}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(r protocol.StoredRule) {
		t.Helper()
		if got, err := st.SaveRule(r); err != nil || got.Version != r.Version {
			t.Fatalf("saved %+v as %+v, %v", r, got, err)
		}
	}
	save(protocol.StoredRule{ID: "gen", Scope: "project", ProjectID: "shop", Body: "Run make generate first.", Version: 1, Author: "Ann's phone"})
	save(protocol.StoredRule{ID: "pnpm", Scope: "host", Body: "Use pnpm.", Version: 2})
	save(protocol.StoredRule{ID: "off", Scope: "host", Body: "Never this.", Version: 3, Disabled: true})
	save(protocol.StoredRule{ID: "gone", Scope: "global", Body: "Old habit.", Version: 1})
	save(protocol.StoredRule{ID: "gone", Scope: "global", Version: 2, Deleted: true})

	create := func(ws string, cfg protocol.SessionConfig) protocol.SessionSnapshot {
		t.Helper()
		cfg.Provider = "demo"
		a, err := m.Create(protocol.CreateSessionRequest{WorkspaceID: ws, Cwd: dirs[ws], Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	ids := func(a protocol.SessionSnapshot) string {
		var out []string
		for _, r := range a.Rules {
			out = append(out, r.ID)
		}
		return strings.Join(out, " ")
	}

	a := create("ws-shop", protocol.SessionConfig{})
	if ids(a) != "gen pnpm" || a.Rules[0].Author != "Ann's phone" {
		t.Fatalf("rules of the project = %+v", a.Rules)
	}
	if text := m.orch.launch[a.ID].SystemPrompt; !strings.Contains(text, "Run make generate first.") || strings.Contains(text, "Never this.") {
		t.Fatalf("system prompt = %q", text)
	}
	if got := ids(create("ws-blog", protocol.SessionConfig{})); got != "pnpm" {
		t.Fatalf("rules of another project = %q", got)
	}
	if got := ids(create("ws-shop", protocol.SessionConfig{NoRules: true, Rules: []protocol.AppliedRule{{ID: "mine", Body: "x", Version: 1}}})); got != "" {
		t.Fatalf("a session without rules got %q", got)
	}

	// An app that keeps rules of its own sends them along: one the host has too counts once, and what the host changed since wins.
	got := create("ws-shop", protocol.SessionConfig{Rules: []protocol.AppliedRule{
		{ID: "gen", Body: "Run make first.", Version: 1},
		{ID: "pnpm", Body: "Use pnpm 12.", Version: 3},
		{ID: "off", Body: "Never this.", Version: 2},
		{ID: "gone", Body: "Old habit.", Version: 1},
		{ID: "copy", Body: "run  make generate FIRST.", Version: 1},
		{ID: "mine", Body: "Write tests.", Version: 1},
	}})
	if ids(got) != "gen pnpm mine" || got.Rules[0].Body != "Run make generate first." || got.Rules[1].Body != "Use pnpm 12." {
		t.Fatalf("merged rules = %+v", got.Rules)
	}

	child, err := m.Create(protocol.CreateSessionRequest{CallerSessionID: got.ID, Config: protocol.SessionConfig{}})
	if err != nil || !slices.Equal(child.Rules, []protocol.AppliedRule{got.Rules[0], got.Rules[1], got.Rules[2]}) {
		t.Fatalf("rules of a child = %+v, %v", child.Rules, err)
	}
	if _, err := m.ProposeRule(a.ID, "use PNPM.", "It is faster."); err == nil {
		t.Fatal("a session proposed a rule the user has")
	}
}
