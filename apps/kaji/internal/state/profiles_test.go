package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProfileOfTheNextSession(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	reviewer := protocol.SessionProfile{ID: "prof-1", Name: "Reviewer", Provider: "codex", Mode: protocol.SessionModePlan, SystemPrompt: "Review only."}
	s.Profiles.Set([]protocol.SessionProfile{reviewer})
	s.ComposerModel.Set("kaji-fast")
	s.ComposerOptions.Set(map[string]any{"fast_mode": true})
	shown := func() string { return core.Untracked(s.Scope, s.ComposerProfile) }

	// A new session starts from the profile; the previous provider's model and options do not come along.
	s.ApplyProfile(reviewer)
	if shown() != "Reviewer" {
		t.Fatalf("the composer shows profile %q", shown())
	}
	s.SendPrompt("Look at the diff")
	entries := core.Untracked(s.Scope, s.Outbox.Entries)
	if len(entries) != 1 || entries[0].Config == nil {
		t.Fatalf("outbox = %+v", entries)
	}
	if c := entries[0].Config; c.ProfileID != "prof-1" || c.Provider != "codex" || c.Model != "" || c.Mode != protocol.SessionModePlan || c.ProviderOptions != nil || c.SystemPrompt != "" {
		t.Fatalf("new session config = %+v", *c)
	}

	// The next draft starts without it.
	s.StartNewSessionDraft()
	if shown() != "" {
		t.Fatalf("a new draft kept profile %q", shown())
	}

	// An existing session keeps the profile it was created from, and applying another one to it leaves the next session alone.
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "se-9", WorkspaceID: "ws-1", Provider: "codex", ProfileID: "prof-0", ProfileName: "Fixer"}})
	s.SelectedSessionID.Set("se-9")
	s.ApplyProfile(reviewer)
	if shown() != "Fixer" || s.SelectedProfileID.GetUntracked() != "" {
		t.Fatalf("the session shows profile %q, the next session would get %q", shown(), s.SelectedProfileID.GetUntracked())
	}
}
