//go:build !js

package server

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceSnoozeLifecycle(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	events := make(chan protocol.SessionAttentionEvent, 16)
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "snooze"}, client.EventHandlers{
		OnSessionAttention: func(ev protocol.SessionAttentionEvent) { events <- ev },
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	// Present but looking at another session, so a finish would normally notify this client.
	if err := cl.SendClientHeartbeat(ctx, protocol.ClientHeartbeat{DeviceType: "desktop", AppVisible: true, LastActivityAt: time.Now().UTC(), FocusedSessionID: "elsewhere"}); err != nil {
		t.Fatal(err)
	}

	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            t.TempDir(),
		Title:          "Snooze",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	next := func() protocol.SessionAttentionEvent {
		select {
		case ev := <-events:
			return ev
		case <-ctx.Done():
			t.Fatal("timed out waiting for session_attention_required")
		}
		return protocol.SessionAttentionEvent{}
	}
	if first := next(); first.SessionID != sessionID || !first.ShouldNotify {
		t.Fatalf("initial finish: %+v", first)
	}
	snap, err := cl.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastUserText != "Summarize this workspace" || snap.LastAssistantText == "" {
		t.Fatalf("previews: user %q assistant %q", snap.LastUserText, snap.LastAssistantText)
	}
	stored := func() protocol.Workspace {
		ws, ok, err := d.store.GetWorkspace(wsID)
		if err != nil || !ok {
			t.Fatalf("get workspace: %v", err)
		}
		return ws
	}
	waitWoken := func(what string) {
		deadline := time.Now().Add(10 * time.Second)
		for stored().SnoozedUntil != nil {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not wake the workspace", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	snooze := func(req protocol.WorkspaceSnoozeRequest) protocol.Workspace {
		req.WorkspaceID = wsID
		ws, err := cl.SetWorkspaceSnooze(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}

	later := time.Now().Add(time.Hour)
	if ws := snooze(protocol.WorkspaceSnoozeRequest{Until: &later}); !ws.IsSnoozed(time.Now()) || !stored().IsSnoozed(time.Now()) {
		t.Fatalf("timed snooze not saved: %+v", ws.SnoozedUntil)
	}
	past := time.Now().Add(-time.Minute)
	if _, err := cl.SetWorkspaceSnooze(ctx, protocol.WorkspaceSnoozeRequest{WorkspaceID: wsID, Until: &past}); err == nil {
		t.Fatal("a past wake time must be rejected")
	}

	// A finish while snoozed stays quiet and keeps the snooze; an error wakes the workspace and notifies.
	d.dispatchSessionAttention(session.AttentionSignal{Session: snap, Reason: protocol.AttentionFinished})
	if ev := next(); ev.ShouldNotify {
		t.Fatal("a snoozed workspace's finish must not notify")
	}
	if !stored().IsSnoozed(time.Now()) {
		t.Fatal("a finish must not wake the workspace")
	}
	d.dispatchSessionAttention(session.AttentionSignal{Session: snap, Reason: protocol.AttentionError})
	if ev := next(); !ev.ShouldNotify {
		t.Fatal("an error must notify")
	}
	waitWoken("an error")

	// New user input wakes an indefinite snooze.
	if ws := snooze(protocol.WorkspaceSnoozeRequest{Indefinite: true}); !protocol.IsSnoozeIndefinite(ws.SnoozedUntil) {
		t.Fatalf("indefinite snooze: %v", ws.SnoozedUntil)
	}
	// A prompt an automation sends (a schedule round, a PR watch update) runs quietly and keeps the snooze.
	if _, err := d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "Schedule fired: check the build"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, sessionID, 15000); err != nil {
		t.Fatal(err)
	}
	if ev := next(); ev.ShouldNotify {
		t.Fatal("a snoozed workspace's automated round must not notify")
	}
	if !protocol.IsSnoozeIndefinite(stored().SnoozedUntil) {
		t.Fatal("an automated prompt must not wake the workspace")
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "One more thing"}); err != nil {
		t.Fatal(err)
	}
	waitWoken("new input")
	if _, err := cl.WaitForFinish(ctx, sessionID, 15000); err != nil {
		t.Fatal(err)
	}
	if snap, _ := cl.GetSession(ctx, sessionID); snap.LastUserText != "One more thing" {
		t.Fatalf("last user text: %q", snap.LastUserText)
	}

	// The wake timer brings the workspace back at its time.
	soon := time.Now().Add(300 * time.Millisecond)
	snooze(protocol.WorkspaceSnoozeRequest{Until: &soon})
	waitWoken("the wake timer")

	// Clear wakes at once, and archiving drops a snooze.
	snooze(protocol.WorkspaceSnoozeRequest{Until: &later})
	if ws := snooze(protocol.WorkspaceSnoozeRequest{Clear: true}); ws.SnoozedUntil != nil {
		t.Fatalf("clear: %v", ws.SnoozedUntil)
	}
	snooze(protocol.WorkspaceSnoozeRequest{Until: &later})
	ws, err := cl.ArchiveWorkspace(ctx, wsID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if ws.SnoozedUntil != nil || stored().SnoozedUntil != nil {
		t.Fatal("archiving must clear the snooze")
	}
	if _, err := cl.SetWorkspaceSnooze(ctx, protocol.WorkspaceSnoozeRequest{WorkspaceID: wsID, Until: &later}); err == nil {
		t.Fatal("an archived workspace cannot be snoozed")
	}
}
