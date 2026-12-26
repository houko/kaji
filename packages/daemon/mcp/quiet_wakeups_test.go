//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSessionToolsDoNotReportTheCallersOwnActions drives the tools a session ends or awaits another session with; a second session that follows the same children still hears about them.
func TestSessionToolsDoNotReportTheCallersOwnActions(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	create := func(title string) protocol.SessionSnapshot {
		ag, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: title}})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	lead, watcher := create("Lead"), create("Watcher")
	// Both stay in a turn, the lead in the one that calls the tools, so every notice waits in a queue of its own.
	for _, id := range []string{lead.ID, watcher.ID} {
		if _, err := am.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "hang forever"}); err != nil {
			t.Fatal(err)
		}
	}
	cs := connect(t, srv, lead.ID)
	child := func(title, prompt string) string {
		var created sessionSummary
		call(t, cs, "create_session", map[string]any{"provider": "demo", "title": title}, &created)
		am.SubscribeFinish(watcher.ID, created.SessionID)
		if prompt != "" {
			call(t, cs, "send_session_prompt", map[string]any{"sessionId": created.SessionID, "prompt": prompt}, nil)
		}
		return created.SessionID
	}
	call(t, cs, "stop_session", map[string]any{"session_id": child("One", "hang forever")}, nil)
	call(t, cs, "cancel_session", map[string]any{"sessionId": child("Two", "hang forever")}, nil)
	call(t, cs, "archive_session", map[string]any{"sessionId": child("Three", "")}, nil)
	call(t, cs, "kill_session", map[string]any{"sessionId": child("Four", "")}, nil)
	call(t, cs, "wait_for_session", map[string]any{"session_id": child("Five", "say hello"), "timeout_ms": 10000}, nil)

	deadline := time.Now().Add(10 * time.Second)
	queue := func(id string) []protocol.QueuedMessage {
		snap, _ := am.Get(id)
		return snap.QueuedMessages
	}
	for len(queue(watcher.ID)) < 5 || len(am.FinishSubscriptions(lead.ID)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still followed: %+v and %+v", am.FinishSubscriptions(watcher.ID), am.FinishSubscriptions(lead.ID))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if q := queue(lead.ID); len(q) != 0 {
		t.Fatalf("the lead was told about its own actions: %+v", q)
	}
	told := map[string]int{}
	for _, q := range queue(watcher.ID) {
		told[q.Source.Event]++
	}
	if told[protocol.SessionNotificationErrored] != 2 || told[protocol.SessionNotificationClosed] != 2 || told[protocol.SessionNotificationFinished] != 1 {
		t.Fatalf("the watcher heard %v", told)
	}
	for _, id := range []string{lead.ID, watcher.ID} {
		if err := am.Abort(id); err != nil {
			t.Fatal(err)
		}
		if _, err := am.WaitForFinish(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
}
