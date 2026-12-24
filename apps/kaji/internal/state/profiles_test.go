package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProfileOfTheNextAgent(t *testing.T) {
	s, _ := newShareTestState(t, mapBackend{}, t.TempDir())
	reviewer := protocol.AgentProfile{ID: "prof-1", Name: "Reviewer", Provider: "codex", Mode: protocol.AgentModePlan, SystemPrompt: "Review only."}
	s.Profiles.Set([]protocol.AgentProfile{reviewer})
	s.ComposerModel.Set("kaji-fast")
	s.ComposerOptions.Set(map[string]any{"fast_mode": true})
	shown := func() string { return core.Untracked(s.Scope, s.ComposerProfile) }

	// A new agent starts from the profile; the previous provider's model and options do not come along.
	s.ApplyProfile(reviewer)
	if shown() != "Reviewer" {
		t.Fatalf("the composer shows profile %q", shown())
	}
	s.SendPrompt("Look at the diff")
	entries := core.Untracked(s.Scope, s.Outbox.Entries)
	if len(entries) != 1 || entries[0].Config == nil {
		t.Fatalf("outbox = %+v", entries)
	}
	if c := entries[0].Config; c.ProfileID != "prof-1" || c.Provider != "codex" || c.Model != "" || c.Mode != protocol.AgentModePlan || c.ProviderOptions != nil || c.SystemPrompt != "" {
		t.Fatalf("new agent config = %+v", *c)
	}

	// The next draft starts without it.
	s.StartNewAgentDraft()
	if shown() != "" {
		t.Fatalf("a new draft kept profile %q", shown())
	}

	// An existing agent keeps the profile it was created from, and applying another one to it leaves the next agent alone.
	s.Agents.Set([]protocol.AgentSnapshot{{ID: "ag-9", WorkspaceID: "ws-1", Provider: "codex", ProfileID: "prof-0", ProfileName: "Fixer"}})
	s.SelectedAgentID.Set("ag-9")
	s.ApplyProfile(reviewer)
	if shown() != "Fixer" || s.SelectedProfileID.GetUntracked() != "" {
		t.Fatalf("the agent shows profile %q, the next agent would get %q", shown(), s.SelectedProfileID.GetUntracked())
	}
}
