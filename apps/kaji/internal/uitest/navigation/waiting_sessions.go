//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WaitingSessions covers a session that ended its turn to wait: its workspace stays under Working and says what it waits for, first a lock, then the sessions it started in another workspace, and it is ready for review only once the last of them ended.
func WaitingSessions(t *testing.T) {
	f := startAttentionRankApp(t)
	app := f.app
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sessionOf := func(workspaceID string) string {
		t.Helper()
		sessions, err := f.cl.ListSessions(ctx, workspaceID, false)
		if err != nil || len(sessions) == 0 {
			t.Fatalf("list the sessions of %s: %v", workspaceID, err)
		}
		return sessions[0].ID
	}
	endTurn := func(sessionID string) {
		t.Helper()
		if _, err := f.cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "Summarize the open work"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.cl.WaitForFinish(ctx, sessionID, 15000); err != nil {
			t.Fatal(err)
		}
	}
	rowSays := func(workspaceID, text string) {
		t.Helper()
		app.WaitFor("id:sidebar-group-inbox:working >> id:ws-row-"+workspaceID, 8*time.Second)
		app.WaitUntil(5*time.Second, func() bool {
			state := "id:ws-state-" + workspaceID
			return app.Exists(state) && app.Find(state).Text == text
		})
	}

	lead, merging, holder := sessionOf(f.ready), f.askingSession, sessionOf(f.idle)
	var workers []string
	for _, title := range []string{"Write the changelog", "Update the version", "Check the links"} {
		worker, err := f.cl.CreateSession(ctx, protocol.CreateSessionRequest{CallerSessionID: lead, NotifyOnFinish: true, WorkspaceID: f.idle, Config: protocol.SessionConfig{Provider: "demo", Title: title}, Prompt: "hello, hang forever"})
		if err != nil {
			t.Fatalf("create %s: %v", title, err)
		}
		workers = append(workers, worker.ID)
	}
	for _, sessionID := range []string{holder, merging} {
		if _, err := f.cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{SessionID: sessionID, Resource: "build"}); err != nil {
			t.Fatal(err)
		}
	}
	endTurn(lead)
	endTurn(merging)
	app.WaitFor("id:sidebar-section-inbox:working", 8*time.Second)
	app.Press("id:sidebar-section-inbox:working")
	rowSays(f.ready, "Waiting for 3 sessions")
	rowSays(f.asking, "Waiting for lock build")
	app.HoverOut()
	app.Settle()
	app.Screenshot("waiting-sessions/sidebar")

	for _, id := range workers {
		if err := f.cl.AbortSession(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("id:sidebar-group-inbox:ready >> id:ws-row-"+f.ready, 20*time.Second)
	rowSays(f.asking, "Waiting for lock build")
}
