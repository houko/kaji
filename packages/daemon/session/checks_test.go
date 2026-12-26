//go:build !js

package session

import (
	"errors"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFailedChecksStartASessionAtRest(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	s := createChild(t, mgr, "", "Dark mode")
	if !mgr.ReadyForChecks(s.ID) {
		t.Fatal("a session at rest should take a report")
	}
	if err := mgr.SendFailedChecks(s.ID, "acme/widgets #9", "Checks failed on commit abc."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool { return len(sp.requestsFor(s.ID)) == 1 })
	waitSettled(t, mgr, s.ID)
	if got := sp.requestsFor(s.ID)[0].Prompt; !strings.Contains(got, `kind="checks"`) || !strings.Contains(got, `change-request="acme/widgets #9"`) || !strings.Contains(got, "Checks failed on commit abc.") || strings.Contains(got, "source-session-id") {
		t.Fatalf("prompt: %q", got)
	}
	rows := toolRows(t, mgr, s.ID, "checks_failed")
	if len(rows) != 1 || rows[0].Item.Detail.Type != protocol.ToolDetailPlainText || rows[0].Item.Detail.Description != "acme/widgets #9" {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestFailedChecksDoNotQueueBehindATurn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	s := createChild(t, mgr, "", "Dark mode")
	refused := func(when string) {
		t.Helper()
		if mgr.ReadyForChecks(s.ID) {
			t.Fatalf("%s: the session is not at rest", when)
		}
		if err := mgr.SendFailedChecks(s.ID, "acme/widgets #9", "Checks failed."); !errors.Is(err, errChecksNotReady) {
			t.Fatalf("%s: %v", when, err)
		}
		if snap, _ := mgr.Get(s.ID); len(snap.QueuedMessages) != 0 {
			t.Fatalf("%s: queued %+v", when, snap.QueuedMessages)
		}
	}

	sp.gate(s.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: s.ID, Text: "work"}); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, sp, s.ID)
	refused("during a turn")
	sp.release(s.ID)
	waitSettled(t, mgr, s.ID)
	if !mgr.ReadyForChecks(s.ID) {
		t.Fatal("after the turn the session should take a report")
	}

	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: s.ID, Text: "needs-permission to clean"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the permission", func() bool { return len(mgr.PendingPermissions()) == 1 })
	refused("while it asks the user")
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: s.ID, PermissionID: mgr.PendingPermissions()[0].Request.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	waitSettled(t, mgr, s.ID)
	if rows := toolRows(t, mgr, s.ID, "checks_failed"); len(rows) != 0 {
		t.Fatalf("rows of refused reports: %+v", rows)
	}
	if mgr.ReadyForChecks("no-such-session") {
		t.Fatal("an unknown session takes no report")
	}
}

// A prompt taken from the queue starts its turn a moment later, and a report must not get in ahead of it.
func TestFailedChecksDoNotOvertakeAQueuedPrompt(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	s := createChild(t, mgr, "", "Dark mode")
	la, _ := mgr.lookup(s.ID)
	la.mu.Lock()
	delivered := la.beginHandoverLocked()
	la.mu.Unlock()
	if mgr.ReadyForChecks(s.ID) {
		t.Fatal("the session is not at rest while a prompt is on its way")
	}
	if _, err := mgr.deliverMessage(protocol.SendSessionMessageRequest{SessionID: s.ID, Text: "Checks failed."}, "", checksSource(protocol.SessionNotificationChecksFailed, "acme/widgets #9")); !errors.Is(err, errChecksNotReady) {
		t.Fatalf("deliver = %v", err)
	}
	if n := len(sp.requestsFor(s.ID)); n != 0 {
		t.Fatalf("the report started %d turns", n)
	}
	delivered()
	if !mgr.ReadyForChecks(s.ID) {
		t.Fatal("the session should take a report once the prompt was delivered")
	}
}

func TestGivenUpChecksAreARowWithoutATurn(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	s := createChild(t, mgr, "", "Dark mode")
	if err := mgr.NoteChecksGivenUp(s.ID, "acme/widgets #9", "The checks still fail."); err != nil {
		t.Fatal(err)
	}
	rows := toolRows(t, mgr, s.ID, "checks_given_up")
	if len(rows) != 1 || rows[0].Item.Detail.Description != "acme/widgets #9" || !strings.Contains(rows[0].Item.Detail.Output, "still fail") {
		t.Fatalf("rows: %+v", rows)
	}
	if snap := waitSettled(t, mgr, s.ID); len(sp.requestsFor(s.ID)) != 0 || snap.Status == protocol.SessionStatusRunning {
		t.Fatalf("giving up started a turn: %+v", sp.requestsFor(s.ID))
	}
}
