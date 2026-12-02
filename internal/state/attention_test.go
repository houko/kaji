package state

import (
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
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
