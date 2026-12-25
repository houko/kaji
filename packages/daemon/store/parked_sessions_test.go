//go:build !js

package store

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParkedSessions(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	park := func(sessionID, provider, session string, seq int64) {
		t.Helper()
		if err := st.ParkSession(sessionID, ParkedSession{Provider: provider, Persistence: protocol.SessionPersistenceHandle{Provider: provider, ProviderSessionID: session}, ParkedSeq: seq}); err != nil {
			t.Fatal(err)
		}
	}
	park("a1", "claude", "old", 3)
	park("a1", "claude", "new", 7)
	park("a1", "codex", "thread", 9)
	park("a2", "claude", "other", 2)

	got, ok, err := st.TakeParkedSession("a1", "claude")
	if err != nil || !ok || got.Persistence.ProviderSessionID != "new" || got.ParkedSeq != 7 || got.ParkedAt.IsZero() {
		t.Fatalf("expected the newest claude session of a1, got %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := st.TakeParkedSession("a1", "claude"); ok {
		t.Fatal("taking a parked session must remove it")
	}

	if err := st.DiscardParkedSessionsAfter("a1", 8); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.TakeParkedSession("a1", "codex"); ok {
		t.Fatal("a session that saw rows after the cut must be discarded")
	}

	if err := st.DeleteSession("a2"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.TakeParkedSession("a2", "claude"); ok {
		t.Fatal("deleting a session must drop its parked sessions")
	}
}
