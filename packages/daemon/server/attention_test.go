//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComputeNotificationPlan(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	sessionTarget := &attentionTarget{kind: "session", id: "a1"}
	present := func(ago time.Duration, visible bool, sessionID string) clientPresence {
		return clientPresence{appVisible: visible, lastActivityAt: now.Add(-ago), focusedSessionID: sessionID}
	}
	cases := []struct {
		name   string
		states []clientPresence
		target *attentionTarget
		push   bool
		want   notificationPlan
	}{
		{name: "nobody connected pushes", push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: -1, shouldPush: true}},
		{name: "push not eligible", push: false, target: sessionTarget, want: notificationPlan{inAppRecipient: -1}},
		{name: "client without heartbeat is absent", states: []clientPresence{{}}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: -1, shouldPush: true}},
		{name: "stale client is absent", states: []clientPresence{present(4*time.Minute, true, "")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: -1, shouldPush: true}},
		{name: "present client gets it in-app", states: []clientPresence{present(time.Minute, true, "other")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: 0}},
		{name: "most recent present client wins", states: []clientPresence{present(2*time.Minute, true, ""), present(10*time.Second, false, ""), present(time.Minute, true, "")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: 1}},
		{name: "visible client focused on the session suppresses everything", states: []clientPresence{present(10*time.Second, true, ""), present(time.Minute, true, "a1")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: -1}},
		{name: "visible client showing the session in its split suppresses everything", states: []clientPresence{{appVisible: true, lastActivityAt: now.Add(-time.Minute), focusedSessionID: "other", splitSessionID: "a1"}}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: -1}},
		{name: "hidden client focused on the session does not suppress", states: []clientPresence{present(time.Minute, false, "a1")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: 0}},
		{name: "future activity is clamped to now", states: []clientPresence{present(-time.Hour, true, "")}, push: true, target: sessionTarget, want: notificationPlan{inAppRecipient: 0}},
		{name: "focused terminal suppresses terminal attention", states: []clientPresence{{appVisible: true, lastActivityAt: now, focusedTerminalID: "t1"}}, push: true, target: &attentionTarget{kind: "terminal", id: "t1"}, want: notificationPlan{inAppRecipient: -1}},
		{name: "nil target never suppresses", states: []clientPresence{present(time.Second, true, "a1")}, push: true, want: notificationPlan{inAppRecipient: 0}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := computeNotificationPlan(c.states, c.target, c.push, now); got != c.want {
				t.Fatalf("plan = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestWithInAppFallback(t *testing.T) {
	now := time.Now()
	states := []clientPresence{{}, {lastActivityAt: now.Add(-time.Hour)}, {lastActivityAt: now.Add(-10 * time.Minute)}}
	push := notificationPlan{inAppRecipient: -1, shouldPush: true}
	if got := withInAppFallback(push, states, func() bool { return true }); got != push {
		t.Fatalf("a reachable push must stay a push, got %+v", got)
	}
	if got := withInAppFallback(push, states, func() bool { return false }); got != (notificationPlan{inAppRecipient: 2}) {
		t.Fatalf("an unreachable push must go to the most recently active client, got %+v", got)
	}
	if got := withInAppFallback(push, []clientPresence{{}}, func() bool { return false }); got != push {
		t.Fatalf("with no heartbeat at all the plan stays, got %+v", got)
	}
	suppressed := notificationPlan{inAppRecipient: -1}
	if got := withInAppFallback(suppressed, states, func() bool { t.Fatal("push targets are not consulted when nothing pushes"); return false }); got != suppressed {
		t.Fatalf("a suppressed plan must stay suppressed, got %+v", got)
	}
}

func TestOncePerUnreadFinish(t *testing.T) {
	var r attentionRouter
	since := time.Now()
	deliver := notificationPlan{inAppRecipient: 0}
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionFinished, &since, notificationPlan{inAppRecipient: -1}); got.inAppRecipient != -1 {
		t.Fatalf("suppressed plan changed: %+v", got)
	}
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionFinished, &since, deliver); got != deliver {
		t.Fatal("a finish the user was not told about must still notify")
	}
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionFinished, &since, deliver); got.inAppRecipient != -1 || got.shouldPush {
		t.Fatalf("the same unread finish notified twice: %+v", got)
	}
	later := since.Add(time.Second)
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionFinished, &later, deliver); got != deliver {
		t.Fatal("a new unread finish must notify")
	}
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionError, &later, deliver); got != deliver {
		t.Fatal("errors are not deduplicated")
	}
	r.forgetSession("a1")
	if got := r.oncePerUnreadFinish("a1", protocol.AttentionFinished, &later, deliver); got != deliver {
		t.Fatal("a forgotten session must notify again")
	}
}

func TestTerminalActivityAttention(t *testing.T) {
	var r attentionRouter
	steps := []struct {
		activity string
		want     string
	}{
		{"idle", ""},
		{"running", ""},
		{"running", ""},
		{"idle", protocol.TerminalAttentionFinished},
		{"idle", ""},
		{"needs-input", protocol.TerminalAttentionNeedsInput},
		{"needs-input", ""},
		{"running", ""},
		{"bogus", ""},
	}
	for i, s := range steps {
		if got := r.applyTerminalActivity("t1", s.activity); got != s.want {
			t.Fatalf("step %d (%s) = %q, want %q", i, s.activity, got, s.want)
		}
	}
	if r.clearTerminalAttention("t1") {
		t.Fatal("a working terminal has no attention to clear")
	}
	r.applyTerminalActivity("t1", "needs-input")
	if !r.clearTerminalAttention("t1") || r.clearTerminalAttention("t1") {
		t.Fatal("attention should clear exactly once")
	}
}

func TestResolveHookActivity(t *testing.T) {
	cases := []struct{ provider, event, state, want string }{
		{"claude", "UserPromptSubmit", "UserPromptSubmit", "running"},
		{"claude", "Stop", "Stop", "idle"},
		{"claude", "Notification", "needs-input", "needs-input"},
		{"claude", "Notification", "", ""},
		{"codex", "PermissionRequest", "PermissionRequest", "needs-input"},
		{"opencode", "session.status.idle", "", "idle"},
		{"unknown", "Stop", "Stop", ""},
	}
	for _, c := range cases {
		if got := resolveHookActivity(c.provider, c.event, c.state); got != c.want {
			t.Errorf("resolveHookActivity(%q,%q,%q) = %q, want %q", c.provider, c.event, c.state, got, c.want)
		}
	}
}

// TestSessionAttentionRoutingE2E drives a real daemon with two clients: the attention event reaches both, only the present client is told to notify, and a client watching the session suppresses the notification.
func TestSessionAttentionRoutingE2E(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dial := func(id string) (*client.Client, chan protocol.SessionAttentionEvent) {
		ch := make(chan protocol.SessionAttentionEvent, 8)
		cl := client.New(client.Options{URL: d.WSURL(), ClientID: id}, client.EventHandlers{
			OnSessionAttention: func(ev protocol.SessionAttentionEvent) { ch <- ev },
		})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl, ch
	}
	watcher, watcherEvents := dial("watcher")
	idle, idleEvents := dial("idle")

	heartbeat := func(cl *client.Client, hb protocol.ClientHeartbeat) {
		if err := cl.SendClientHeartbeat(ctx, hb); err != nil {
			t.Fatal(err)
		}
	}
	waitPresence := func(want int) {
		for {
			n := 0
			for _, a := range d.attentionAudience(protocol.MsgSessionAttentionEvent) {
				if !a.presence.lastActivityAt.IsZero() {
					n++
				}
			}
			if n == want {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %d heartbeats", want)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	next := func(ch chan protocol.SessionAttentionEvent) protocol.SessionAttentionEvent {
		select {
		case ev := <-ch:
			return ev
		case <-ctx.Done():
			t.Fatal("timed out waiting for session_attention_required")
		}
		return protocol.SessionAttentionEvent{}
	}

	// The watcher is present but looks at another session; the idle client never reported activity.
	heartbeat(watcher, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: "elsewhere"})
	waitPresence(1)

	res, err := watcher.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            t.TempDir(),
		Title:          "Attention",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Session == nil {
		t.Fatal("workspace created without its initial session")
	}
	sessionID := res.Session.ID

	w := next(watcherEvents)
	i := next(idleEvents)
	if w.SessionID != sessionID || w.Reason != protocol.AttentionFinished || !w.ShouldNotify {
		t.Fatalf("watcher event %+v", w)
	}
	if i.ShouldNotify {
		t.Fatal("only the present client may notify")
	}
	if w.Notification.Data["sessionId"] != sessionID || w.Notification.Body == "" {
		t.Fatalf("notification payload %+v", w.Notification)
	}

	// Reading the session and marking the workspace unread go through the RPCs.
	if _, err := idle.ClearWorkspaceAttention(ctx, res.Workspace.ID); err != nil {
		t.Fatal(err)
	}
	if snap, _ := d.sessions.Get(sessionID); snap.AttentionRequired {
		t.Fatal("workspace clear left attention on")
	}
	if marked, err := idle.MarkWorkspaceUnread(ctx, res.Workspace.ID); err != nil || marked != sessionID {
		t.Fatalf("mark unread = %q, %v", marked, err)
	}
	if sessions, err := idle.ClearSessionAttention(ctx, sessionID); err != nil || len(sessions) != 1 || sessions[0].AttentionRequired {
		t.Fatalf("clear session attention = %+v, %v", sessions, err)
	}
	if _, err := idle.MarkWorkspaceUnread(ctx, "missing"); err == nil {
		t.Fatal("expected an error for an unknown workspace")
	}

	// Now the watcher looks at the session: the next finish notifies nobody.
	heartbeat(watcher, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: sessionID})
	for {
		var focused string
		for _, a := range d.attentionAudience(protocol.MsgSessionAttentionEvent) {
			if a.presence.focusedSessionID != "" {
				focused = a.presence.focusedSessionID
			}
		}
		if focused == sessionID {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for the focus heartbeat")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if _, err := watcher.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "Once more"}); err != nil {
		t.Fatal(err)
	}
	if w := next(watcherEvents); w.ShouldNotify {
		t.Fatal("a client focused on the session must suppress the notification")
	}
	if i := next(idleEvents); i.ShouldNotify {
		t.Fatal("the idle client must not notify either")
	}
}
