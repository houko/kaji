//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A new session's first prompt carries the creator's stall limit, as schedule runs send theirs.
func TestTurnStallOverrideOnCreatePrompt(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	one := 1
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:              t.TempDir(),
		Config:           protocol.SessionConfig{Provider: "stall-test", Title: "Stall session"},
		Prompt:           "hang",
		TurnStallMinutes: &one,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if n := len(stallRows(t, mgr, ag.ID)); n != 1 {
		t.Fatalf("got %d stalled rows, want 1", n)
	}
}
