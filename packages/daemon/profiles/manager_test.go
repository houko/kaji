//go:build !js

package profiles

import (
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
}
