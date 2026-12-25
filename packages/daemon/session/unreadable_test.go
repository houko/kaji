//go:build !js

package session

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pruningHost records which of the surviving sessions it was told to keep.
type pruningHost struct {
	survivingTurn
	ids  []string
	kept map[string]bool
}

func (h *pruningHost) LiveTurns(string) ([]providers.LiveTurn, bool) { return nil, false }
func (h *pruningHost) Prune(keep func(string) bool) {
	for _, id := range h.ids {
		h.kept[id] = keep(id)
	}
}

// A session whose record cannot be read still exists: what it left behind waits for the record to be repaired.
func TestUnreadableSessionIsNotTakenForGone(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"good", "bad"} {
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: id, WorkspaceID: "ws-" + id, Provider: "demo"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, other := range []string{"bad", "deleted"} {
		if err := st.SaveFinishSubscription(store.FinishSubscription{ID: "sub-" + other, CallerSessionID: "good", ChildSessionID: other}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveParentQuestion(store.ParentQuestion{ID: "q-" + other, AskerSessionID: other, ParentSessionID: "good"}); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sessions SET data = '{"id":' WHERE id = 'bad'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	t.Cleanup(func() { _ = st.Close() })

	host := &pruningHost{ids: []string{"good", "bad", "deleted"}, kept: make(map[string]bool)}
	mgr, err := NewManager(st, providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host))
	if err != nil {
		t.Fatal(err)
	}
	if list := mgr.List("", true); len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("sessions = %+v", list)
	}
	mgr.ReattachSessions()
	if !host.kept["good"] || !host.kept["bad"] || host.kept["deleted"] {
		t.Errorf("sessions kept = %v", host.kept)
	}
	if subs, err := st.ListFinishSubscriptions(); err != nil || len(subs) != 1 || subs[0].ID != "sub-bad" {
		t.Errorf("subscriptions = %+v, %v", subs, err)
	}
	if qs, err := st.ListParentQuestions(); err != nil || len(qs) != 1 || qs[0].ID != "q-bad" {
		t.Errorf("questions = %+v, %v", qs, err)
	}
	if !mgr.HasUnreadable("ws-bad") || mgr.HasUnreadable("ws-good") {
		t.Error("the workspace of the unreadable session is not known")
	}
}
