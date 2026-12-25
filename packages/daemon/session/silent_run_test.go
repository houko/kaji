//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func silentLabels(runID string) map[string]string {
	return map[string]string{protocol.LabelScheduleRun: runID, protocol.LabelScheduleSilent: runID}
}

func TestSettleAttentionSilentRun(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	earlier := now.Add(-time.Minute)
	silent := silentLabels("run-1")

	quiet := protocol.SessionSnapshot{Labels: silent}
	if got := settleAttention(&quiet, false, false, now); got != "" || quiet.AttentionRequired {
		t.Fatalf("a silent finish raised %q (attention %v)", got, quiet.AttentionRequired)
	}
	pending := protocol.SessionSnapshot{Labels: silent, AttentionRequired: true, AttentionReason: "permission:Bash"}
	if got := settleAttention(&pending, false, false, now); got != "" || pending.AttentionRequired {
		t.Fatalf("a silent finish after a permission raised %q (attention %v)", got, pending.AttentionRequired)
	}
	failed := protocol.SessionSnapshot{Labels: silent}
	if got := settleAttention(&failed, true, false, now); got != protocol.AttentionError || failed.AttentionReason != protocol.AttentionError {
		t.Fatalf("a silent run's error must notify, got %q", got)
	}
	notified := protocol.SessionSnapshot{Labels: silent, AttentionRequired: true, AttentionReason: protocol.AttentionFinished, AttentionTimestamp: &earlier}
	if got := settleAttention(&notified, false, false, now); got != protocol.AttentionFinished || !notified.AttentionTimestamp.Equal(earlier) {
		t.Fatalf("a notified silent run lost its attention: %q %v", got, notified.AttentionTimestamp)
	}
}

func TestSilentRunPermissionStillNotifies(t *testing.T) {
	mgr, signals := newAttentionTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo", Mode: "default", Labels: silentLabels("run-1")},
		Prompt: "Please run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sig := waitSignal(t, signals); sig.Reason != protocol.AttentionPermission {
		t.Fatalf("expected a permission signal, got %+v", sig)
	}
	snap, _ := mgr.Get(ag.ID)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case sig := <-signals:
		t.Fatalf("the silent finish raised %+v", sig)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRaiseAttentionAndEndSilentRun(t *testing.T) {
	mgr, signals := newAttentionTestManager(t)
	create := func() protocol.SessionSnapshot {
		ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Labels: silentLabels("run-1")}, Prompt: "Summarize the workspace"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
			t.Fatal(err)
		}
		return ag
	}

	quiet := create()
	if snap, _ := mgr.Get(quiet.ID); snap.AttentionRequired {
		t.Fatal("a quiet round must be born read")
	}
	if archived, err := mgr.EndSilentRun(quiet.ID, "run-other", true); err != nil || archived {
		t.Fatalf("another run's end archived the session: %v %v", archived, err)
	}
	archived, err := mgr.EndSilentRun(quiet.ID, "run-1", true)
	if err != nil || !archived {
		t.Fatalf("quiet round not archived: %v %v", archived, err)
	}
	snap, _ := mgr.Get(quiet.ID)
	if !snap.Archived || snap.Labels[protocol.LabelScheduleSilent] != "" || snap.Labels[protocol.LabelScheduleRun] != "run-1" {
		t.Fatalf("after the quiet round: archived=%v labels=%v", snap.Archived, snap.Labels)
	}

	alerted := create()
	if _, err := mgr.RaiseAttention(alerted.ID, protocol.AttentionFinished, "**Build** is red"); err != nil {
		t.Fatal(err)
	}
	sig := waitSignal(t, signals)
	if sig.Session.ID != alerted.ID || sig.Reason != protocol.AttentionFinished || sig.Message != "**Build** is red" || sig.UnreadSince == nil {
		t.Fatalf("raise signal %+v", sig)
	}
	if archived, _ := mgr.EndSilentRun(alerted.ID, "run-1", true); archived {
		t.Fatal("a round that raised attention must stay visible")
	}
	if snap, _ := mgr.Get(alerted.ID); snap.Archived || !snap.AttentionRequired || snap.Labels[protocol.LabelScheduleSilent] != "" {
		t.Fatalf("after the alerted round: %+v", snap)
	}
	if _, err := mgr.RaiseAttention(quiet.ID, protocol.AttentionFinished, "late"); err == nil {
		t.Fatal("raising attention on an archived session should fail")
	}
}
