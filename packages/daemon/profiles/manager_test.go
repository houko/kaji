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

func TestProfileCacheInvalidationAndIsolation(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := NewManager(st)

	list1, err := m.ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	// Mutating the returned slice must not corrupt the manager's cache.
	origName := list1[0].Name
	list1[0].Name = "MUTATED"
	list2, err := m.ListProfiles()
	if err != nil || list2[0].Name != origName {
		t.Fatalf("cache corrupted by caller mutation: got %q want %q", list2[0].Name, origName)
	}

	saved, err := m.SaveProfile(protocol.SessionProfile{Name: "Café Planner", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	found, err := m.Find("café planner")
	if err != nil || found.ID != saved.ID {
		t.Fatalf("Find after SaveProfile = %+v, %v", found, err)
	}

	if err := m.DeleteProfile(saved.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Find(saved.ID); err == nil {
		t.Fatal("deleted profile still returned from cache")
	}
}

func TestDiscoverSkillsCacheInvalidation(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := &Manager{}

	root := filepath.Join(ws, ".agents", "skills")
	emptySub := filepath.Join(root, "later")
	if err := os.MkdirAll(emptySub, 0o755); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(root, "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("---\nname: alpha\ndescription: v1\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}

	findDesc := func(skills []protocol.AgentSkill, id string) (string, bool) {
		for _, s := range skills {
			if s.ID == id {
				return s.Description, true
			}
		}
		return "", false
	}

	// Prime cache, verify hit, then edit SKILL.md in place with a different size.
	s1 := m.DiscoverSkills(ws)
	if desc, ok := findDesc(s1, "workspace:alpha"); !ok || desc != "v1" {
		t.Fatalf("initial alpha = %q (%v)", desc, ok)
	}
	if _, ok := findDesc(s1, "workspace:later"); ok {
		t.Fatal("empty subdir should not produce a skill")
	}
	if err := os.WriteFile(skillPath, []byte("---\nname: alpha\ndescription: version-two\n---\nupdated body"), 0o644); err != nil {
		t.Fatal(err)
	}
	s2 := m.DiscoverSkills(ws)
	if desc, ok := findDesc(s2, "workspace:alpha"); !ok || desc != "version-two" {
		t.Fatalf("edited SKILL.md not detected: got %q (%v)", desc, ok)
	}

	// Add SKILL.md into the previously empty subdirectory.
	if err := os.WriteFile(filepath.Join(emptySub, "SKILL.md"), []byte("---\nname: later\ndescription: appeared\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	s3 := m.DiscoverSkills(ws)
	if desc, ok := findDesc(s3, "workspace:later"); !ok || desc != "appeared" {
		t.Fatalf("new SKILL.md in existing subdir not detected: got %q (%v)", desc, ok)
	}

	// Remove alpha's SKILL.md.
	if err := os.Remove(skillPath); err != nil {
		t.Fatal(err)
	}
	s4 := m.DiscoverSkills(ws)
	if _, ok := findDesc(s4, "workspace:alpha"); ok {
		t.Fatal("deleted SKILL.md still returned from cache")
	}
}

// The server saves profiles through a manager of its own, and sessions look them up through another one.
func TestManagersOfOneStoreAgree(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	settings, sessions := NewManager(st), NewManager(st)
	if _, err := sessions.Find("Planner"); err == nil {
		t.Fatal("found a profile nobody saved")
	}
	saved, err := settings.SaveProfile(protocol.SessionProfile{Name: "Planner", Provider: "demo", Model: "small"})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := sessions.Find("planner"); err != nil || p.Model != "small" {
		t.Fatalf("a saved profile is %+v, %v for the other manager", p, err)
	}
	saved.Model = "large"
	if _, err := settings.SaveProfile(saved); err != nil {
		t.Fatal(err)
	}
	if p, err := sessions.Find("planner"); err != nil || p.Model != "large" {
		t.Fatalf("a changed profile is %+v, %v for the other manager", p, err)
	}
	if err := settings.DeleteProfile(saved.ID); err != nil {
		t.Fatal(err)
	}
	if p, err := sessions.Find("planner"); err == nil {
		t.Fatalf("a deleted profile is still there for the other manager: %+v", p)
	}
}
