//go:build !js

package session

import (
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newReceiptTestManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func userRows(t *testing.T, mgr *Manager, sessionID string) []protocol.TimelineItem {
	t.Helper()
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.TimelineItem
	for _, row := range tl.Rows {
		if row.Item.Type == protocol.TimelineUserMessage {
			out = append(out, row.Item)
		}
	}
	return out
}

// waitIdle polls until the session has no running turn, nothing queued, and wantRows user rows.
func waitIdle(t *testing.T, mgr *Manager, sessionID string, wantRows int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		snap, _ := mgr.Get(sessionID)
		idle := snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing && len(snap.QueuedMessages) == 0
		if idle && len(userRows(t, mgr, sessionID)) == wantRows {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not settle: status=%s queued=%d", sessionID, snap.Status, len(snap.QueuedMessages))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSendMessageClientMessageIDIsIdempotent(t *testing.T) {
	mgr := newReceiptTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Summarize the files", ClientMessageID: "  cm-1  "}
	if _, err := mgr.SendMessage(req); err != nil {
		t.Fatal(err)
	}
	// A retry after a dropped socket must not start a second turn.
	if _, err := mgr.SendMessage(req); err != nil {
		t.Fatalf("retry: %v", err)
	}
	waitIdle(t, mgr, ag.ID, 1)
	if _, err := mgr.SendMessage(req); err != nil {
		t.Fatalf("retry after finish: %v", err)
	}

	rows := userRows(t, mgr, ag.ID)
	if len(rows) != 1 {
		t.Fatalf("expected exactly one user row, got %d", len(rows))
	}
	if rows[0].ID != "cm-1" {
		t.Fatalf("user row should carry the normalized client message ID, got %q", rows[0].ID)
	}

	conflict := req
	conflict.Text = "Something else"
	if _, err := mgr.SendMessage(conflict); !errors.Is(err, ErrRequestKeyConflict) {
		t.Fatalf("expected key conflict, got %v", err)
	}
}

func TestSendMessageClientMessageIDSurvivesQueue(t *testing.T) {
	mgr := newReceiptTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "First task"}); err != nil {
		t.Fatal(err)
	}
	queued := protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Second task", ClientMessageID: "cm-queued"}
	snap, err := mgr.SendMessage(queued)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].ClientMessageID != "cm-queued" {
		t.Fatalf("expected the message to be queued with its client ID, got %+v", snap.QueuedMessages)
	}
	// Retrying while it waits in the queue must not queue it twice.
	snap, err = mgr.SendMessage(queued)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.QueuedMessages) > 1 {
		t.Fatalf("retry queued a duplicate: %+v", snap.QueuedMessages)
	}

	waitIdle(t, mgr, ag.ID, 2)
	rows := userRows(t, mgr, ag.ID)
	if len(rows) != 2 {
		t.Fatalf("expected two user rows, got %d", len(rows))
	}
	if rows[1].ID != "cm-queued" || rows[1].Text != "Second task" {
		t.Fatalf("dispatched queued row should keep the client ID, got %+v", rows[1])
	}
}

func TestSendMessageReceiptPendingReportsUnknownOutcome(t *testing.T) {
	mgr := newReceiptTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Hello", ClientMessageID: "cm-crash"}
	// Simulate a daemon that stopped after recording the pending receipt but before confirming delivery.
	if err := mgr.store.SaveMessageReceipt(ag.ID, "cm-crash", store.MessageReceipt{Fingerprint: messageFingerprint(req), State: store.MessageReceiptPending}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(req); !errors.Is(err, ErrRequestOutcomeUnknown) {
		t.Fatalf("expected unknown outcome, got %v", err)
	}
	if rows := userRows(t, mgr, ag.ID); len(rows) != 0 {
		t.Fatalf("an unknown-outcome send must not dispatch again, got %d rows", len(rows))
	}
}

func TestSendMessageFailedDeliveryCanRetrySameID(t *testing.T) {
	mgr := newReceiptTestManager(t)
	req := protocol.SendSessionMessageRequest{SessionID: "se-missing", Text: "Hello", ClientMessageID: "cm-x"}
	if _, err := mgr.SendMessage(req); err == nil {
		t.Fatal("expected an error for a missing session")
	}
	if _, ok, err := mgr.store.GetMessageReceipt("se-missing", "cm-x"); err != nil || ok {
		t.Fatalf("a rejected send must leave no receipt (ok=%v err=%v)", ok, err)
	}
}

func TestCreateSessionWithCallerChosenID(t *testing.T) {
	mgr := newReceiptTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{SessionID: "se-chosen", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if ag.ID != "se-chosen" {
		t.Fatalf("expected caller-chosen ID, got %q", ag.ID)
	}
	if _, err := mgr.Create(protocol.CreateSessionRequest{SessionID: "se-chosen", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}}); err == nil || err.Error() != "session_id_conflict" {
		t.Fatalf("expected session_id_conflict, got %v", err)
	}
}

func TestCreateSessionCallerChosenIDConcurrentClaims(t *testing.T) {
	mgr := newReceiptTestManager(t)
	const n = 8
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			_, err := mgr.Create(protocol.CreateSessionRequest{SessionID: "se-race", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
			errs <- err
		}()
	}
	close(start)
	created := 0
	for i := 0; i < n; i++ {
		err := <-errs
		switch {
		case err == nil:
			created++
		case !errors.Is(err, ErrSessionIDConflict):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if created != 1 {
		t.Fatalf("exactly one create may claim the ID, got %d", created)
	}
}
