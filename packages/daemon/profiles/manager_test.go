//go:build !js

package profiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFind(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := NewManager(st)
	find := func(ref, wantID, wantPrompt string) {
		t.Helper()
		p, err := m.Find(ref)
		if err != nil || p.ID != wantID || wantPrompt != "" && p.SystemPrompt != wantPrompt {
			t.Fatalf("Find(%q) = %+v, %v; want %s", ref, p, err, wantID)
		}
	}
	save := func(p protocol.SessionProfile) protocol.SessionProfile {
		t.Helper()
		saved, err := m.SaveProfile(p)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	find("builtin-reviewer", "builtin-reviewer", "")
	find(" code reviewer ", "builtin-reviewer", "")

	// An edited built-in profile replaces the original.
	save(protocol.SessionProfile{ID: "builtin-reviewer", Name: "Code Reviewer", Provider: "claude", SystemPrompt: "Mine."})
	find("builtin-reviewer", "builtin-reviewer", "Mine.")
	list, err := m.ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range list {
		if seen[p.ID] {
			t.Fatalf("two profiles have the ID %s", p.ID)
		}
		seen[p.ID] = true
	}
	if len(list) != len(builtinProfiles()) {
		t.Fatalf("%d profiles, want %d", len(list), len(builtinProfiles()))
	}

	// The user's own profile wins over a built-in one with its name, and two of the user's need an ID.
	own := save(protocol.SessionProfile{Name: "Architect", Provider: "demo"})
	find("architect", own.ID, "")
	twin := save(protocol.SessionProfile{Name: "architect", Provider: "demo"})
	if _, err := m.Find("Architect"); err == nil || !strings.Contains(err.Error(), own.ID) || !strings.Contains(err.Error(), twin.ID) {
		t.Fatalf("an ambiguous name must list the IDs: %v", err)
	}
	if _, err := m.Find("  "); err == nil {
		t.Fatal("found a profile without a name")
	}
	if _, err := m.Find("does-not-exist"); err == nil || !strings.Contains(err.Error(), "available:") {
		t.Fatalf("missing profile error should list available profiles: %v", err)
	}
}

func TestDiscoverSkillsPrecedence(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	writeSkill := func(base, dir, content string) {
		t.Helper()
		p := filepath.Join(base, dir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(filepath.Join(ws, ".agents", "skills"), "shared", "---\nname: shared\ndescription: from agents\n---\nbody")
	writeSkill(filepath.Join(ws, ".claude", "skills"), "shared", "---\nname: shared\ndescription: from claude\n---\nbody")
	writeSkill(filepath.Join(ws, ".claude", "skills"), "diff-review", "---\nname: diff-review\ndescription: workspace override\n---\nbody")
	writeSkill(filepath.Join(home, ".kaji", "skills"), "user-only", "# Fallback lead line\nmore text")

	skills := (&Manager{}).DiscoverSkills(ws)
	byID := map[string]protocol.AgentSkill{}
	for _, s := range skills {
		byID[s.ID] = s
	}
	if s, ok := byID["workspace:shared"]; !ok || s.Description != "from agents" {
		t.Fatalf("workspace .agents/skills must win over .claude/skills: %+v", s)
	}
	if s, ok := byID["workspace:diff-review"]; !ok || s.Description != "workspace override" {
		t.Fatalf("workspace skill must override builtin: %+v", s)
	}
	if _, dup := byID["builtin:diff-review"]; dup {
		t.Fatal("builtin diff-review should not appear when overridden by workspace")
	}
	if s, ok := byID["user:user-only"]; !ok || s.Name != "user-only" || s.Description == "" {
		t.Fatalf("user skill fallback failed: %+v", s)
	}
}
