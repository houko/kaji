//go:build !js

package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSettleAttention(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	earlier := now.Add(-time.Minute)
	cases := []struct {
		name       string
		in         protocol.SessionSnapshot
		failed     bool
		continues  bool
		wantSignal string
		wantReason string
		wantStamp  *time.Time
	}{
		{name: "finish raises finished", wantSignal: protocol.AttentionFinished, wantReason: protocol.AttentionFinished, wantStamp: &now},
		{name: "error raises error", failed: true, wantSignal: protocol.AttentionError, wantReason: protocol.AttentionError, wantStamp: &now},
		{name: "queued follow-up raises nothing", continues: true},
		{
			name:       "pending permission ends with the turn",
			in:         protocol.SessionSnapshot{AttentionRequired: true, AttentionReason: "permission:Bash"},
			wantSignal: protocol.AttentionFinished, wantReason: protocol.AttentionFinished, wantStamp: &now,
		},
		{
			name:       "unread finish keeps its timestamp",
			in:         protocol.SessionSnapshot{AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: &earlier},
			wantSignal: protocol.AttentionFinished, wantReason: protocol.AttentionFinished, wantStamp: &earlier,
		},
		{
			name:       "unread error is not re-announced",
			in:         protocol.SessionSnapshot{AttentionRequired: true, AttentionReason: protocol.AttentionError, AttentionTimestamp: &earlier},
			failed:     true,
			wantReason: protocol.AttentionError, wantStamp: &earlier,
		},
		{
			name:       "error outranks an unread finish",
			in:         protocol.SessionSnapshot{AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: &earlier},
			failed:     true,
			wantSignal: protocol.AttentionError, wantReason: protocol.AttentionError, wantStamp: &now,
		},
		{
			name:       "finish leaves an unread error alone",
			in:         protocol.SessionSnapshot{AttentionRequired: true, AttentionReason: protocol.AttentionError, AttentionTimestamp: &earlier},
			wantReason: protocol.AttentionError, wantStamp: &earlier,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := c.in
			got := settleAttention(&snap, c.failed, c.continues, now)
			if got != c.wantSignal {
				t.Fatalf("signal = %q, want %q", got, c.wantSignal)
			}
			if snap.AttentionReason != c.wantReason || snap.AttentionRequired != (c.wantReason != "") {
				t.Fatalf("attention = %v/%q, want %q", snap.AttentionRequired, snap.AttentionReason, c.wantReason)
			}
			if (snap.AttentionTimestamp == nil) != (c.wantStamp == nil) || (c.wantStamp != nil && !snap.AttentionTimestamp.Equal(*c.wantStamp)) {
				t.Fatalf("timestamp = %v, want %v", snap.AttentionTimestamp, c.wantStamp)
			}
		})
	}
}

func newAttentionTestManager(t *testing.T) (*Manager, chan AttentionSignal) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	signals := make(chan AttentionSignal, 16)
	unsub := mgr.Subscribe("attention-test", Listener{OnAttention: func(sig AttentionSignal) { signals <- sig }})
	t.Cleanup(unsub)
	return mgr, signals
}

func waitSignal(t *testing.T, ch chan AttentionSignal) AttentionSignal {
	t.Helper()
	select {
	case sig := <-ch:
		return sig
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an attention signal")
	}
	return AttentionSignal{}
}

func TestManagerFinishAttentionReadAndUnread(t *testing.T) {
	mgr, signals := newAttentionTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo"},
		Prompt:      "Summarize the workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := waitSignal(t, signals)
	if sig.Reason != protocol.AttentionFinished || sig.Session.ID != ag.ID || sig.UnreadSince == nil {
		t.Fatalf("unexpected signal %+v", sig)
	}
	snap, _ := mgr.Get(ag.ID)
	if !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionFinished || snap.AttentionTimestamp == nil {
		t.Fatalf("finished attention not stored: %+v", snap)
	}
	msg, err := mgr.LastAssistantMessage(ag.ID)
	if err != nil || !strings.Contains(msg, "Analysis for") {
		t.Fatalf("last assistant message %q err=%v", msg, err)
	}

	if _, err := mgr.MarkWorkspaceUnread("ws-1"); err == nil {
		t.Fatal("an unread session must not be marked unread again")
	}
	if cleared := mgr.ClearWorkspaceAttention("ws-1"); len(cleared) != 1 || cleared[0] != ag.ID {
		t.Fatalf("workspace clear returned %v", cleared)
	}
	if snap, _ := mgr.Get(ag.ID); snap.AttentionRequired || snap.AttentionTimestamp != nil {
		t.Fatalf("attention not cleared: %+v", snap)
	}
	marked, err := mgr.MarkWorkspaceUnread("ws-1")
	if err != nil || marked != ag.ID {
		t.Fatalf("mark unread = %q, %v", marked, err)
	}
	if snap, _ := mgr.Get(ag.ID); !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionFinished {
		t.Fatalf("unread not restored: %+v", snap)
	}
	if snap, err := mgr.ClearAttention(ag.ID); err != nil || snap.AttentionRequired {
		t.Fatalf("clear attention: %+v %v", snap, err)
	}
	if _, err := mgr.ClearAttention("missing"); err == nil {
		t.Fatal("expected an error for an unknown session")
	}

	// A new turn clears attention when it starts and raises a fresh finish when it ends.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Again"}); err != nil {
		t.Fatal(err)
	}
	next := waitSignal(t, signals)
	if next.Reason != protocol.AttentionFinished || next.UnreadSince == nil || !next.UnreadSince.After(*sig.UnreadSince) {
		t.Fatalf("second finish signal %+v", next)
	}
}

func TestManagerPermissionAttentionStaysWhilePending(t *testing.T) {
	mgr, signals := newAttentionTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-2",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "Please run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := waitSignal(t, signals)
	if sig.Reason != protocol.AttentionPermission || sig.UnreadSince != nil {
		t.Fatalf("expected a permission signal, got %+v", sig)
	}
	snap, err := mgr.ClearAttention(ag.ID)
	if err != nil || !snap.AttentionRequired || len(snap.PendingPermissions) != 1 {
		t.Fatalf("pending permission attention must stay: %+v %v", snap, err)
	}
	if cleared := mgr.ClearWorkspaceAttention("ws-2"); len(cleared) != 0 {
		t.Fatalf("workspace clear touched a pending permission: %v", cleared)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if fin := waitSignal(t, signals); fin.Reason != protocol.AttentionFinished {
		t.Fatalf("expected the finish after the permission, got %+v", fin)
	}
}
