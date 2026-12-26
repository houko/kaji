package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPresenceTracker(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	p := newPresenceTracker("desktop", true, t0)
	if hb := p.heartbeat(); !hb.LastActivityAt.Equal(t0) || !hb.AppVisible || hb.DeviceType != "desktop" {
		t.Fatalf("initial heartbeat %+v", hb)
	}
	if !p.recordActivity(t0.Add(time.Second)) {
		t.Fatal("first activity should send a heartbeat")
	}
	if p.recordActivity(t0.Add(2 * time.Second)) {
		t.Fatal("activity within the throttle must not send another heartbeat")
	}
	if !p.recordActivity(t0.Add(7 * time.Second)) {
		t.Fatal("activity after the throttle should send a heartbeat")
	}
	if p.update("", "", true, t0.Add(8*time.Second)) {
		t.Fatal("nothing changed")
	}
	if !p.update("a1", "", true, t0.Add(9*time.Second)) {
		t.Fatal("focusing a session is a change")
	}
	hb := p.heartbeat()
	if hb.FocusedSessionID != "a1" || !hb.LastActivityAt.Equal(t0.Add(9*time.Second)) {
		t.Fatalf("focus not reported as activity: %+v", hb)
	}
	if !p.update("a1", "", false, t0.Add(20*time.Second)) {
		t.Fatal("hiding the app is a change")
	}
	hb = p.heartbeat()
	if hb.AppVisible || !hb.LastActivityAt.Equal(t0.Add(9*time.Second)) || !hb.AppVisibilityChangedAt.Equal(t0.Add(20*time.Second)) {
		t.Fatalf("hiding must not count as activity: %+v", hb)
	}
	p.update("a1", "", true, t0.Add(30*time.Second))
	if hb := p.heartbeat(); !hb.LastActivityAt.Equal(t0.Add(30 * time.Second)) {
		t.Fatalf("coming back counts as activity: %+v", hb)
	}
}

func TestPresenceTrackerTakesInputInOtherApps(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	p := newPresenceTracker("desktop", false, t0)
	p.recordInputAt(t0.Add(-time.Minute))
	if hb := p.heartbeat(); !hb.LastActivityAt.Equal(t0) {
		t.Fatalf("input older than the last activity moved it: %+v", hb)
	}
	p.recordInputAt(t0.Add(5 * time.Minute))
	if hb := p.heartbeat(); !hb.LastActivityAt.Equal(t0.Add(5*time.Minute)) || hb.AppVisible {
		t.Fatalf("input in another app is activity without showing the app: %+v", hb)
	}
}

func TestAttentionClearerClearsOnEnteringFocus(t *testing.T) {
	unread := &protocol.SessionSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: protocol.AttentionFinished}
	read := &protocol.SessionSnapshot{ID: "a1"}
	var c attentionClearer
	if got := c.observe("a1", false, unread); got != "" {
		t.Fatal("must wait until connected")
	}
	if got := c.observe("a1", true, unread); got != "a1" {
		t.Fatalf("entering focus should clear, got %q", got)
	}
	clear(c.inFlight)
	// Still on screen: a later finish stays unread until the user comes back.
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatalf("a finish while on screen must stay unread, got %q", got)
	}
	// Working in its composer reads it; a request for another session does nothing.
	c.request("b1")
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatalf("a request for another session must not clear, got %q", got)
	}
	c.request("a1")
	if got := c.observe("a1", true, unread); got != "a1" {
		t.Fatalf("typing in the session's composer should clear, got %q", got)
	}
	clear(c.inFlight)
	c.observe("", true, nil)
	if got := c.observe("a1", true, read); got != "" {
		t.Fatalf("a read session needs no clear, got %q", got)
	}
	c.observe("", true, nil)
	asking := &protocol.SessionSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: "permission:Bash"}
	if got := c.observe("a1", true, asking); got != "" {
		t.Fatalf("a pending permission is never cleared by viewing, got %q", got)
	}
	c.observe("b1", true, nil)
	c.inFlight["a1"] = true
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatal("no second clear while one is in flight")
	}
	if got := c.observe("b1", true, &protocol.SessionSnapshot{ID: "b1", AttentionRequired: true, AttentionReason: protocol.AttentionFinished}); got != "b1" {
		t.Fatalf("another session's clear holds back b1's: %q", got)
	}
}

func TestNotificationLinkTarget(t *testing.T) {
	cases := map[string]string{
		"kaji://session/a1":           "session:a1",
		"paseo://session/a1?x=1":      "session:a1",
		"kaji://terminal/w1/t1":       "terminal:w1:t1",
		"kaji://terminal//t1":         "terminal::t1",
		"kaji://pair?offer=abc":       "",
		"kaji://session/":             "",
		"https://example.com/agent/a": "",
	}
	for in, want := range cases {
		if got := NotificationLinkTarget(in); got != want {
			t.Errorf("NotificationLinkTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAttentionSession(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	session := func(id string, minute int, mut func(*protocol.SessionSnapshot)) protocol.SessionSnapshot {
		a := protocol.SessionSnapshot{ID: id, WorkspaceID: "ws", Status: protocol.SessionStatusIdle, UpdatedAt: base.Add(time.Duration(minute) * time.Minute)}
		if mut != nil {
			mut(&a)
		}
		return a
	}
	permission := func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p1", SessionID: a.ID, ToolName: "Bash"}}
	}
	question := func(a *protocol.SessionSnapshot) {
		a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q1", SessionID: a.ID, Kind: "question"}}
	}
	failed := func(a *protocol.SessionSnapshot) {
		a.Status, a.AttentionRequired, a.AttentionReason = protocol.SessionStatusError, true, protocol.AttentionError
	}
	usageLimited := func(a *protocol.SessionSnapshot) {
		a.Status, a.AttentionRequired, a.AttentionReason = protocol.SessionStatusError, true, protocol.AttentionError
		reset := base.Add(time.Hour)
		a.UsageLimit = &protocol.SessionUsageLimit{RunID: "r1", ResetAt: &reset, AutoResume: true}
	}
	unread := func(a *protocol.SessionSnapshot) {
		a.AttentionRequired, a.AttentionReason = true, protocol.AttentionFinished
	}
	childOf := func(parent string, then func(*protocol.SessionSnapshot)) func(*protocol.SessionSnapshot) {
		return func(a *protocol.SessionSnapshot) {
			a.ParentSessionID = parent
			if then != nil {
				then(a)
			}
		}
	}

	for _, tc := range []struct {
		name     string
		sessions []protocol.SessionSnapshot
		want     string
	}{
		{"sibling waiting on approval wins over a newer unread finish", []protocol.SessionSnapshot{session("a", 9, unread), session("b", 1, permission)}, "b"},
		{"permission reason without the request loaded yet", []protocol.SessionSnapshot{session("a", 9, nil), session("b", 1, func(a *protocol.SessionSnapshot) { a.AttentionRequired, a.AttentionReason = true, "permission:Bash" })}, "b"},
		{"child question opens its top-level session", []protocol.SessionSnapshot{session("root", 1, nil), session("mid", 2, childOf("root", nil)), session("leaf", 3, childOf("mid", question)), session("other", 9, failed)}, "root"},
		{"question by reason before its request loads outranks failure", []protocol.SessionSnapshot{session("a", 9, failed), session("b", 1, func(a *protocol.SessionSnapshot) { a.AttentionRequired, a.AttentionReason = true, "question:plan" })}, "b"},
		{"question outranks failure", []protocol.SessionSnapshot{session("a", 9, failed), session("b", 1, question)}, "b"},
		{"only a failure", []protocol.SessionSnapshot{session("a", 1, nil), session("b", 2, failed)}, "b"},
		{"failure outranks usage limit", []protocol.SessionSnapshot{session("a", 9, usageLimited), session("b", 1, failed)}, "b"},
		{"usage limit with no reset to wait for ranks as a failure", []protocol.SessionSnapshot{session("a", 1, failed), session("b", 9, func(a *protocol.SessionSnapshot) { failed(a); a.UsageLimit = &protocol.SessionUsageLimit{RunID: "r1"} })}, "b"},
		{"usage limit outranks unread finish", []protocol.SessionSnapshot{session("a", 9, unread), session("b", 1, usageLimited)}, "b"},
		{"most recent of equal rank", []protocol.SessionSnapshot{session("a", 1, unread), session("b", 5, unread), session("c", 3, unread)}, "b"},
		{"nothing pending", []protocol.SessionSnapshot{session("a", 1, nil), session("b", 2, func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusRunning })}, ""},
		{"read failure is not pending", []protocol.SessionSnapshot{session("a", 1, func(a *protocol.SessionSnapshot) { a.Status = protocol.SessionStatusError })}, ""},
		{"other workspaces and archived sessions are ignored", []protocol.SessionSnapshot{
			session("a", 1, func(a *protocol.SessionSnapshot) { a.WorkspaceID = "elsewhere"; permission(a) }),
			session("b", 2, func(a *protocol.SessionSnapshot) { a.Archived = true; permission(a) }),
		}, ""},
		{"child of an archived session opens itself", []protocol.SessionSnapshot{session("root", 1, func(a *protocol.SessionSnapshot) { a.Archived = true }), session("child", 2, childOf("root", permission))}, "child"},
		{"parent cycle stops", []protocol.SessionSnapshot{session("a", 1, childOf("b", permission)), session("b", 2, childOf("a", nil))}, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := attentionSession(tc.sessions, "ws"); got != tc.want {
				t.Fatalf("attentionSession = %q, want %q", got, tc.want)
			}
		})
	}
}

// Leaving a conversation on a phone reads what arrived in it, but answers no permission.
func TestAttentionClearerClearsOnLeaving(t *testing.T) {
	c := &attentionClearer{}
	if id := c.leave(nil); id != "" {
		t.Fatalf("cleared %q of nobody", id)
	}
	if id := c.leave(&protocol.SessionSnapshot{ID: "a", AttentionRequired: true, AttentionReason: "permission:shell"}); id != "" {
		t.Fatalf("cleared the permission of %q", id)
	}
	if id := c.leave(&protocol.SessionSnapshot{ID: "a"}); id != "" {
		t.Fatalf("cleared %q, which had nothing", id)
	}
	if id := c.leave(&protocol.SessionSnapshot{ID: "a", AttentionRequired: true, AttentionReason: protocol.AttentionFinished}); id != "a" {
		t.Fatalf("cleared %q, want the session just left", id)
	}
}
