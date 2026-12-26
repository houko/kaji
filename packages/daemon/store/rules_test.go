//go:build !js

package store

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNewerVersionOfARuleWins(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	save := func(r protocol.StoredRule) protocol.StoredRule {
		t.Helper()
		got, err := s.SaveRule(r)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r := protocol.StoredRule{ID: "a", Scope: "host", Body: " Use pnpm. ", Reason: "faster", Version: 4}
	if got := save(r); got.Body != "Use pnpm." || got.UpdatedAt.IsZero() {
		t.Fatalf("saved %+v", got)
	}
	r.Body = "Use npm."
	if got := save(r); got.Body != "Use pnpm." {
		t.Fatalf("the same version replaced the rule: %+v", got)
	}
	if got := save(protocol.StoredRule{ID: "a", Scope: "host", Body: "x", Reason: "y", Version: 5, Deleted: true}); got.Body != "" || got.Reason != "" {
		t.Fatalf("a deleted rule keeps its text: %+v", got)
	}
	if got := save(r); !got.Deleted {
		t.Fatalf("an older copy brought a deleted rule back: %+v", got)
	}
	for _, bad := range []protocol.StoredRule{
		{ID: "b", Scope: "host", Version: 1},
		{ID: "b", Scope: "project", Body: "x", Version: 1},
		{ID: "b", Scope: "host", ProjectID: "p", Body: "x", Version: 1},
		{ID: "b", Scope: "team", Body: "x", Version: 1},
		{ID: "b", Scope: "host", Body: "x"},
		{ID: "b", Scope: "host", Body: strings.Repeat("x", protocol.MaxStoredRuleChars+1), Version: 1},
	} {
		if _, err := s.SaveRule(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if _, err := s.SaveProject(protocol.Project{ID: "p", Name: "p", Path: home}); err != nil {
		t.Fatal(err)
	}
	save(protocol.StoredRule{ID: "c", Scope: "project", ProjectID: "p", Body: "x", Version: 1})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if list, err := s.ListRules(); err != nil || len(list) != 2 || !list[0].Deleted || list[1].Body != "x" {
		t.Fatalf("rules after a restart = %+v, %v", list, err)
	}
	if err := s.DeleteProject("p"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListRules(); len(list) != 1 {
		t.Fatalf("rules of a deleted project stayed: %+v", list)
	}
}
