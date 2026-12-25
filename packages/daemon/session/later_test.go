//go:build !js

package session

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newLaterTest(t *testing.T) (*store.Store, *limitProvider, *Manager, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider()}
	mgr := newLimitManager(t, st, p)
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "limit-test"}})
	if err != nil {
		t.Fatal(err)
	}
	return st, p, mgr, ag.ID
}

func addLater(t *testing.T, mgr *Manager, id, text string, wait time.Duration) protocol.LaterMessage {
	t.Helper()
	snap, err := mgr.AddLater(protocol.LaterAddRequest{SessionID: id, Text: text, SendAt: time.Now().Add(wait)})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(snap.LaterMessages, func(m protocol.LaterMessage) bool { return m.Text == text })
	if i < 0 {
		t.Fatalf("%q is not among %+v", text, snap.LaterMessages)
	}
	return snap.LaterMessages[i]
}

// saw reports whether the agent got exactly these prompts; a prompt may carry context before its text.
func saw(p *limitProvider, want ...string) bool {
	got := p.received()
	return len(got) == len(want) && !slices.ContainsFunc(want, func(w string) bool { return !strings.HasSuffix(strings.TrimSpace(got[slices.Index(want, w)]), w) })
}

func TestLaterMessagesAreSentAtTheirTime(t *testing.T) {
	_, p, mgr, id := newLaterTest(t)
	addLater(t, mgr, id, "tomorrow", 24*time.Hour)
	addLater(t, mgr, id, "second", 300*time.Millisecond)
	addLater(t, mgr, id, "first", 150*time.Millisecond)
	snap, _ := mgr.Get(id)
	if snap.LaterMessages[0].Text != "first" || snap.LaterMessages[2].Text != "tomorrow" {
		t.Fatalf("messages %+v, want the earliest first", snap.LaterMessages)
	}
	if snap.Status != protocol.SessionStatusIdle || len(snap.QueuedMessages) != 0 || len(p.received()) != 0 {
		t.Fatalf("a message for later put the session to work: %+v", snap)
	}
	snap = waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool {
		return saw(p, "first", "second") && s.Status == protocol.SessionStatusIdle && len(s.LaterMessages) == 1
	})
	if snap.LaterMessages[0].Text != "tomorrow" {
		t.Fatalf("left %+v, want tomorrow's", snap.LaterMessages)
	}
}

func TestLaterMessageSentNowOrWithdrawn(t *testing.T) {
	_, p, mgr, id := newLaterTest(t)
	now, gone := addLater(t, mgr, id, "now", time.Hour), addLater(t, mgr, id, "gone", 2*time.Hour)
	if _, err := mgr.ChangeLater(protocol.LaterChangeRequest{SessionID: id, MessageID: gone.ID, Action: protocol.LaterWithdraw}); err != nil {
		t.Fatal(err)
	}
	snap, err := mgr.ChangeLater(protocol.LaterChangeRequest{SessionID: id, MessageID: now.ID, Action: protocol.LaterSendNow})
	if err != nil || len(snap.LaterMessages) != 0 {
		t.Fatalf("left %+v, %v", snap.LaterMessages, err)
	}
	waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool { return saw(p, "now") && s.Status == protocol.SessionStatusIdle })
	for _, req := range []protocol.LaterChangeRequest{
		{SessionID: id, MessageID: now.ID, Action: protocol.LaterSendNow},
		{SessionID: id, MessageID: gone.ID, Action: protocol.LaterWithdraw},
		{SessionID: id, MessageID: now.ID, Action: "other"},
		{SessionID: "nosuch", MessageID: now.ID, Action: protocol.LaterSendNow},
	} {
		if _, err := mgr.ChangeLater(req); err == nil {
			t.Errorf("%+v was accepted", req)
		}
	}
}

func TestLaterMessageSurvivesARestart(t *testing.T) {
	st, _, mgr, id := newLaterTest(t)
	msg := addLater(t, mgr, id, "after the restart", 24*time.Hour)
	// The daemon was down when the time came.
	la, _ := mgr.lookup(id)
	la.mu.Lock()
	snap := la.snap
	la.laterTimer.Stop()
	la.mu.Unlock()
	msg.SendAt = time.Now().Add(-time.Minute)
	snap.LaterMessages = []protocol.LaterMessage{msg}
	if _, err := st.SaveSession(snap); err != nil {
		t.Fatal(err)
	}
	p := &limitProvider{Provider: providers.NewMockProvider()}
	next := newLimitManager(t, st, p)
	waitSession(t, next, id, func(s protocol.SessionSnapshot) bool {
		return saw(p, "after the restart") && len(s.LaterMessages) == 0 && s.Status == protocol.SessionStatusIdle
	})
	// A daemon that stopped after the send and before it forgot the message finds it still waiting, and must not send it twice.
	cur, _ := next.Get(id)
	if _, err := next.sendLater(id, msg); err != nil {
		t.Fatal(err)
	}
	if after, _ := next.Get(id); !saw(p, "after the restart") || after.Status != cur.Status {
		t.Fatalf("the message was sent again: %q", p.received())
	}
}

func TestArchivedSessionKeepsItsLaterMessages(t *testing.T) {
	_, p, mgr, id := newLaterTest(t)
	addLater(t, mgr, id, "wait for me", 100*time.Millisecond)
	if _, err := mgr.Archive(id, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(250 * time.Millisecond)
	if snap, _ := mgr.Get(id); len(p.received()) != 0 || len(snap.LaterMessages) != 1 {
		t.Fatalf("an archived session got %q and kept %+v", p.received(), snap.LaterMessages)
	}
	if _, err := mgr.AddLater(protocol.LaterAddRequest{SessionID: id, Text: "x", SendAt: time.Now().Add(time.Hour)}); err == nil {
		t.Error("an archived session took a message")
	}
	if _, err := mgr.Archive(id, false); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, id, func(protocol.SessionSnapshot) bool { return saw(p, "wait for me") })
}

func TestLaterMessageThatCannotBeSentSaysWhy(t *testing.T) {
	_, p, mgr, id := newLaterTest(t)
	msg := addLater(t, mgr, id, "too late", 100*time.Millisecond)
	la, _ := mgr.lookup(id)
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusClosed
	la.mu.Unlock()
	snap := waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool {
		return len(s.LaterMessages) == 1 && s.LaterMessages[0].Error != ""
	})
	if snap.LaterMessages[0].ID != msg.ID || len(p.received()) != 0 {
		t.Fatalf("kept %+v after sending %q", snap.LaterMessages, p.received())
	}
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusIdle
	la.mu.Unlock()
	if _, err := mgr.ChangeLater(protocol.LaterChangeRequest{SessionID: id, MessageID: msg.ID, Action: protocol.LaterSendNow}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, id, func(s protocol.SessionSnapshot) bool { return saw(p, "too late") && len(s.LaterMessages) == 0 })
}

func TestLaterMessageLimits(t *testing.T) {
	_, _, mgr, id := newLaterTest(t)
	for _, req := range []protocol.LaterAddRequest{
		{SessionID: id, SendAt: time.Now().Add(time.Hour)},
		{SessionID: id, Text: "past", SendAt: time.Now().Add(-time.Second)},
		{SessionID: id, Text: "no time"},
		{SessionID: id, Text: "far", SendAt: time.Now().Add(protocol.MaxSnoozeAhead + time.Hour)},
		{SessionID: "nosuch", Text: "x", SendAt: time.Now().Add(time.Hour)},
	} {
		if _, err := mgr.AddLater(req); err == nil {
			t.Errorf("%+v was accepted", req)
		}
	}
	for range protocol.MaxLaterMessages {
		if _, err := mgr.AddLater(protocol.LaterAddRequest{SessionID: id, Text: "x", SendAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.AddLater(protocol.LaterAddRequest{SessionID: id, Text: "one more", SendAt: time.Now().Add(time.Hour)}); err == nil {
		t.Error("a message past the limit was accepted")
	}
	if err := mgr.Delete(id); err != nil {
		t.Fatal(err)
	}
}
