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

func TestSessionLifecyclePermissionQueueRewindFork(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := providers.NewRegistry(protocol.DaemonConfig{})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}

	permCh := make(chan protocol.SessionPermissionRequest, 1)
	unsub := mgr.Subscribe("test", Listener{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamPermissionRequested && ev.Permission != nil {
				permCh <- *ev.Permission
			}
		},
	})
	defer unsub()

	dir := t.TempDir()
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         dir,
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "Please run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wait for permission prompt and approve it.
	select {
	case perm := <-permCh:
		if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
			SessionID:    ag.ID,
			PermissionID: perm.ID,
			Decision:     protocol.PermissionAllowOnce,
		}); err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for permission request")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	waitRes, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if waitRes.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("expected idle after turn, got %s (err=%s)", waitRes.Session.Status, waitRes.Session.LastError)
	}
	if !strings.Contains(waitRes.LastMessage, "Analysis for") {
		t.Fatalf("unexpected final assistant message: %q", waitRes.LastMessage)
	}

	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Rows) < 4 {
		t.Fatalf("expected >=4 timeline rows, got %d", len(tl.Rows))
	}

	// Fork the session and verify cloned timeline.
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID, AtSequence: 2})
	if err != nil {
		t.Fatal(err)
	}
	forkTL, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: forked.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(forkTL.Rows) != 2 {
		t.Fatalf("expected 2 forked timeline rows, got %d", len(forkTL.Rows))
	}

	// Rewind original session at its first prompt (sequence 1), which removes that prompt too.
	rewound, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rewound.Epoch != 2 {
		t.Fatalf("expected epoch 2 after rewind, got %d", rewound.Epoch)
	}
	afterRewind, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRewind.Rows) != 0 {
		t.Fatalf("expected no active rows after rewinding at the first prompt, got %d", len(afterRewind.Rows))
	}
}
