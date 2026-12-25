package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The composer names, and its menus change, what the agent on screen runs, however it came there.
func TestComposerTakesTheSettingsOfTheOpenAgent(t *testing.T) {
	shows := func(t *testing.T, s *AppState, provider, model, mode, thinking string) {
		t.Helper()
		got := []string{s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(), s.ComposerThinking.GetUntracked()}
		for i, want := range []string{provider, model, mode, thinking} {
			if got[i] != want {
				t.Fatalf("the composer has %q, want %q", got, []string{provider, model, mode, thinking})
			}
		}
	}
	_, s, _ := startArchiveApp(t, "a", "b")
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "ag-a", WorkspaceID: "a", Provider: "claude", Model: "opus", Mode: "plan", ThinkingOption: "high"},
		{ID: "ag-b", WorkspaceID: "b", Provider: "codex", Model: "gpt-6-luna", Mode: "full-access", ThinkingOption: "low"},
		{ID: "ag-plain", WorkspaceID: "b", Provider: "pi"},
	})
	s.SelectWorkspace("a")
	shows(t, s, "claude", "opus", "plan", "high")
	s.SelectWorkspace("b")
	shows(t, s, "codex", "gpt-6-luna", "full-access", "low")

	// An agent that runs its provider's defaults takes nothing from the one shown before.
	s.SelectSession("ag-plain")
	shows(t, s, "pi", "", "default", "medium")
}
