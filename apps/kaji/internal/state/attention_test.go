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
		t.Fatal("focusing an agent is a change")
	}
	hb := p.heartbeat()
	if hb.FocusedAgentID != "a1" || !hb.LastActivityAt.Equal(t0.Add(9*time.Second)) {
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
	unread := &protocol.AgentSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: protocol.AttentionFinished}
	read := &protocol.AgentSnapshot{ID: "a1"}
	var c attentionClearer
	if got := c.observe("a1", false, unread); got != "" {
		t.Fatal("must wait until connected")
	}
	if got := c.observe("a1", true, unread); got != "a1" {
		t.Fatalf("entering focus should clear, got %q", got)
	}
	c.inFlight = false
	// Still on screen: a later finish stays unread until the user comes back.
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatalf("a finish while on screen must stay unread, got %q", got)
	}
	// Working in its composer reads it; a request for another agent does nothing.
	c.request("b1")
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatalf("a request for another agent must not clear, got %q", got)
	}
	c.request("a1")
	if got := c.observe("a1", true, unread); got != "a1" {
		t.Fatalf("typing in the agent's composer should clear, got %q", got)
	}
	c.inFlight = false
	c.observe("", true, nil)
	if got := c.observe("a1", true, read); got != "" {
		t.Fatalf("a read agent needs no clear, got %q", got)
	}
	c.observe("", true, nil)
	asking := &protocol.AgentSnapshot{ID: "a1", AttentionRequired: true, AttentionReason: "permission:Bash"}
	if got := c.observe("a1", true, asking); got != "" {
		t.Fatalf("a pending permission is never cleared by viewing, got %q", got)
	}
	c.observe("b1", true, nil)
	c.inFlight = true
	if got := c.observe("a1", true, unread); got != "" {
		t.Fatal("no second clear while one is in flight")
	}
}

func TestNotificationLinkTarget(t *testing.T) {
	cases := map[string]string{
		"kaji://agent/a1":             "agent:a1",
		"paseo://agent/a1?x=1":        "agent:a1",
		"kaji://terminal/w1/t1":       "terminal:w1:t1",
		"kaji://terminal//t1":         "terminal::t1",
		"kaji://pair?offer=abc":       "",
		"kaji://agent/":               "",
		"https://example.com/agent/a": "",
	}
	for in, want := range cases {
		if got := NotificationLinkTarget(in); got != want {
			t.Errorf("NotificationLinkTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAttentionAgent(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	agent := func(id string, minute int, mut func(*protocol.AgentSnapshot)) protocol.AgentSnapshot {
		a := protocol.AgentSnapshot{ID: id, WorkspaceID: "ws", Status: protocol.AgentStatusIdle, UpdatedAt: base.Add(time.Duration(minute) * time.Minute)}
		if mut != nil {
			mut(&a)
		}
		return a
	}
	permission := func(a *protocol.AgentSnapshot) {
		a.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "p1", AgentID: a.ID, ToolName: "Bash"}}
	}
	question := func(a *protocol.AgentSnapshot) {
		a.PendingQuestions = []protocol.AgentQuestionRequest{{ID: "q1", AgentID: a.ID, Kind: "question"}}
	}
	failed := func(a *protocol.AgentSnapshot) {
		a.Status, a.AttentionRequired, a.AttentionReason = protocol.AgentStatusError, true, protocol.AttentionError
	}
	usageLimited := func(a *protocol.AgentSnapshot) {
		a.Status, a.AttentionRequired, a.AttentionReason = protocol.AgentStatusError, true, protocol.AttentionError
		reset := base.Add(time.Hour)
		a.UsageLimit = &protocol.AgentUsageLimit{RunID: "r1", ResetAt: &reset, AutoResume: true}
	}
	unread := func(a *protocol.AgentSnapshot) {
		a.AttentionRequired, a.AttentionReason = true, protocol.AttentionFinished
	}
	childOf := func(parent string, then func(*protocol.AgentSnapshot)) func(*protocol.AgentSnapshot) {
		return func(a *protocol.AgentSnapshot) {
			a.ParentAgentID = parent
			if then != nil {
				then(a)
			}
		}
	}

	for _, tc := range []struct {
		name   string
		agents []protocol.AgentSnapshot
		want   string
	}{
		{"sibling waiting on approval wins over a newer unread finish", []protocol.AgentSnapshot{agent("a", 9, unread), agent("b", 1, permission)}, "b"},
		{"permission reason without the request loaded yet", []protocol.AgentSnapshot{agent("a", 9, nil), agent("b", 1, func(a *protocol.AgentSnapshot) { a.AttentionRequired, a.AttentionReason = true, "permission:Bash" })}, "b"},
		{"child question opens its top-level agent", []protocol.AgentSnapshot{agent("root", 1, nil), agent("mid", 2, childOf("root", nil)), agent("leaf", 3, childOf("mid", question)), agent("other", 9, failed)}, "root"},
		{"question by reason before its request loads outranks failure", []protocol.AgentSnapshot{agent("a", 9, failed), agent("b", 1, func(a *protocol.AgentSnapshot) { a.AttentionRequired, a.AttentionReason = true, "question:plan" })}, "b"},
		{"question outranks failure", []protocol.AgentSnapshot{agent("a", 9, failed), agent("b", 1, question)}, "b"},
		{"only a failure", []protocol.AgentSnapshot{agent("a", 1, nil), agent("b", 2, failed)}, "b"},
		{"failure outranks usage limit", []protocol.AgentSnapshot{agent("a", 9, usageLimited), agent("b", 1, failed)}, "b"},
		{"usage limit with no reset to wait for ranks as a failure", []protocol.AgentSnapshot{agent("a", 1, failed), agent("b", 9, func(a *protocol.AgentSnapshot) { failed(a); a.UsageLimit = &protocol.AgentUsageLimit{RunID: "r1"} })}, "b"},
		{"usage limit outranks unread finish", []protocol.AgentSnapshot{agent("a", 9, unread), agent("b", 1, usageLimited)}, "b"},
		{"most recent of equal rank", []protocol.AgentSnapshot{agent("a", 1, unread), agent("b", 5, unread), agent("c", 3, unread)}, "b"},
		{"nothing pending", []protocol.AgentSnapshot{agent("a", 1, nil), agent("b", 2, func(a *protocol.AgentSnapshot) { a.Status = protocol.AgentStatusRunning })}, ""},
		{"read failure is not pending", []protocol.AgentSnapshot{agent("a", 1, func(a *protocol.AgentSnapshot) { a.Status = protocol.AgentStatusError })}, ""},
		{"other workspaces and archived agents are ignored", []protocol.AgentSnapshot{
			agent("a", 1, func(a *protocol.AgentSnapshot) { a.WorkspaceID = "elsewhere"; permission(a) }),
			agent("b", 2, func(a *protocol.AgentSnapshot) { a.Archived = true; permission(a) }),
		}, ""},
		{"child of an archived agent opens itself", []protocol.AgentSnapshot{agent("root", 1, func(a *protocol.AgentSnapshot) { a.Archived = true }), agent("child", 2, childOf("root", permission))}, "child"},
		{"parent cycle stops", []protocol.AgentSnapshot{agent("a", 1, childOf("b", permission)), agent("b", 2, childOf("a", nil))}, "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := attentionAgent(tc.agents, "ws"); got != tc.want {
				t.Fatalf("attentionAgent = %q, want %q", got, tc.want)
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
	if id := c.leave(&protocol.AgentSnapshot{ID: "a", AttentionRequired: true, AttentionReason: "permission:shell"}); id != "" {
		t.Fatalf("cleared the permission of %q", id)
	}
	if id := c.leave(&protocol.AgentSnapshot{ID: "a"}); id != "" {
		t.Fatalf("cleared %q, which had nothing", id)
	}
	if id := c.leave(&protocol.AgentSnapshot{ID: "a", AttentionRequired: true, AttentionReason: protocol.AttentionFinished}); id != "a" {
		t.Fatalf("cleared %q, want the agent just left", id)
	}
}
