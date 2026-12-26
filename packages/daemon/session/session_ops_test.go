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

func newOpsTestManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func waitPermission(t *testing.T, ch <-chan protocol.SessionPermissionRequest) protocol.SessionPermissionRequest {
	t.Helper()
	select {
	case p := <-ch:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for permission request")
	}
	return protocol.SessionPermissionRequest{}
}

func subscribePermissions(t *testing.T, mgr *Manager) <-chan protocol.SessionPermissionRequest {
	t.Helper()
	ch := make(chan protocol.SessionPermissionRequest, 4)
	unsub := mgr.Subscribe(t.Name(), Listener{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamPermissionRequested && ev.Permission != nil {
				ch <- *ev.Permission
			}
		},
	})
	t.Cleanup(unsub)
	return ch
}

func toolOutputs(t *testing.T, mgr *Manager, sessionID string) []string {
	t.Helper()
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range tl.Rows {
		if r.Item.Type == protocol.TimelineToolCall && r.Item.Detail != nil {
			out = append(out, r.Item.Detail.Command+" => "+r.Item.Detail.Output)
		}
	}
	return out
}

func TestPermissionDenyMessageReachesProvider(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		SessionID:    ag.ID,
		PermissionID: perm.ID,
		Decision:     protocol.PermissionDeny,
		Message:      "use the read-only check instead",
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range toolOutputs(t, mgr, ag.ID) {
		if strings.Contains(o, "Denied by user: use the read-only check instead") {
			found = true
		}
	}
	if !found {
		t.Fatalf("denial message not delivered to provider: %v", toolOutputs(t, mgr, ag.ID))
	}
}

func TestPermissionAllowWithUpdatedInput(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		SessionID:    ag.ID,
		PermissionID: perm.ID,
		Decision:     protocol.PermissionAllowOnce,
		UpdatedInput: map[string]any{"command": "git status --porcelain"},
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, o := range toolOutputs(t, mgr, ag.ID) {
		if strings.HasPrefix(o, "git status --porcelain =>") {
			found = true
		}
	}
	if !found {
		t.Fatalf("updated input not applied: %v", toolOutputs(t, mgr, ag.ID))
	}
}

func TestPermissionDenyInterruptStopsTurn(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		SessionID:    ag.ID,
		PermissionID: perm.ID,
		Decision:     protocol.PermissionDeny,
		Interrupt:    true,
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("expected idle after interrupt, got %s", res.Session.Status)
	}
	if strings.Contains(res.LastMessage, "Analysis for") {
		t.Fatalf("turn should have been interrupted before the final summary, got %q", res.LastMessage)
	}
}

func TestUpdateMergesLabels(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo", Labels: map[string]string{"team": "core", "tier": "1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	upd, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Labels: map[string]string{"tier": "", "owner": "ops"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"team": "core", "owner": "ops"}
	if len(upd.Labels) != len(want) {
		t.Fatalf("labels = %v, want %v", upd.Labels, want)
	}
	for k, v := range want {
		if upd.Labels[k] != v {
			t.Fatalf("labels = %v, want %v", upd.Labels, want)
		}
	}
}

func TestDetachClearsParent(t *testing.T) {
	mgr := newOpsTestManager(t)
	parent, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := mgr.Detach(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.ParentSessionID != "" {
		t.Fatalf("parent=%q", snap.ParentSessionID)
	}
	if subs := mgr.ListSubagents(parent.ID); len(subs) != 0 {
		t.Fatalf("parent still lists %d subagents", len(subs))
	}
	if _, err := mgr.Detach(child.ID); err == nil {
		t.Fatal("expected error detaching a session that is no longer a subagent")
	}
	if _, err := mgr.Detach("se-missing"); err == nil {
		t.Fatal("expected error for unknown session")
	}
}

func TestReloadInterruptsRunningTurnAndRestoresSession(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:    t.TempDir(),
		Config: protocol.SessionConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitPermission(t, perms)
	if _, err := mgr.Archive(ag.ID, true); err != nil {
		t.Fatal(err)
	}

	snap, size, err := mgr.Reload(context.Background(), ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status != protocol.SessionStatusIdle || snap.Archived || len(snap.PendingPermissions) != 0 || snap.AttentionRequired {
		t.Fatalf("unexpected snapshot after reload: status=%s archived=%v perms=%d attention=%v", snap.Status, snap.Archived, len(snap.PendingPermissions), snap.AttentionRequired)
	}
	if size == 0 {
		t.Fatal("expected the existing timeline to be kept")
	}

	// A reloaded session accepts a new prompt and finishes it.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "summarize"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Session.Status != protocol.SessionStatusIdle || !strings.Contains(res.LastMessage, "Analysis for") {
		t.Fatalf("status=%s last=%q", res.Session.Status, res.LastMessage)
	}

	if _, _, err := mgr.Reload(context.Background(), "se-missing"); err == nil {
		t.Fatal("expected error for unknown session")
	}
}

func TestMergeLabelsDropsEmptyResult(t *testing.T) {
	if got := mergeLabels(map[string]string{"a": "1"}, map[string]string{"a": ""}); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

// Snapshots handed out earlier share the lists of pending prompts, so answering one must leave them as they were.
func TestAnsweringAPromptLeavesEarlierSnapshotsAlone(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "perm-1"}, {ID: "perm-2"}}
	la.snap.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "qst-1"}, {ID: "qst-2"}}
	la.mu.Unlock()
	before, _ := mgr.Get(ag.ID)
	mgr.clearPendingPermission(la, "perm-1", "allow")
	mgr.clearPendingQuestion(la, "qst-1")
	if p, q := before.PendingPermissions, before.PendingQuestions; p[0].ID != "perm-1" || p[1].ID != "perm-2" || q[0].ID != "qst-1" || q[1].ID != "qst-2" {
		t.Fatalf("earlier snapshot now holds %+v and %+v", p, q)
	}
	if now, _ := mgr.Get(ag.ID); len(now.PendingPermissions) != 1 || now.PendingPermissions[0].ID != "perm-2" || len(now.PendingQuestions) != 1 || now.PendingQuestions[0].ID != "qst-2" {
		t.Fatalf("session holds %+v and %+v", now.PendingPermissions, now.PendingQuestions)
	}
}

// Clients read a snapshot's labels while they get it, so the restart marks must not change the map of an earlier one.
func TestRestartMarksLeaveEarlierSnapshotsAlone(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Labels: map[string]string{"team": "a"}}})
	if err != nil {
		t.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusRunning
	la.mu.Unlock()
	running, _ := mgr.Get(ag.ID)
	if n := mgr.CaptureRunningForRestart(); n != 1 {
		t.Fatalf("marked %d sessions, want 1", n)
	}
	marked, _ := mgr.Get(ag.ID)
	la.mu.Lock()
	la.snap.Status = protocol.SessionStatusIdle
	la.mu.Unlock()
	if n := mgr.ResumeRecoveredSessions(""); n != 1 {
		t.Fatalf("resumed %d sessions, want 1", n)
	}
	if running.Labels[resumeOnStartupLabel] != "" || marked.Labels[resumeOnStartupLabel] != "true" {
		t.Fatalf("earlier snapshots now hold the labels %v and %v", running.Labels, marked.Labels)
	}
	if now, _ := mgr.Get(ag.ID); now.Labels[resumeOnStartupLabel] != "" || now.Labels["team"] != "a" {
		t.Fatalf("labels after the resume = %v", now.Labels)
	}
}

// The end of a turn takes back its open prompts; the provider hears of it later, and that must not hide how the turn ended.
func TestPromptTakenBackLateKeepsTheAttentionOfTheTurn(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.AttentionRequired, la.snap.AttentionReason = true, protocol.AttentionError
	la.mu.Unlock()
	mgr.clearPendingPermission(la, "perm-1", "canceled")
	mgr.clearPendingQuestion(la, "qst-1")
	if now, _ := mgr.Get(ag.ID); !now.AttentionRequired || now.AttentionReason != protocol.AttentionError {
		t.Fatalf("attention = %v %q", now.AttentionRequired, now.AttentionReason)
	}
}

// A message taken from the queue is on its way to a turn, so the session cannot move yet: the move would refuse the message and lose it.
func TestSessionDoesNotMoveBetweenTheQueueAndTheTurn(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	delivered := la.beginHandoverLocked()
	la.mu.Unlock()
	if _, blocker, err := mgr.MoveBlocker(ag.ID); err != nil || blocker == nil || blocker.Code != protocol.SessionMoveBlockBusy {
		t.Fatalf("blocker = %+v, %v", blocker, err)
	}
	delivered()
	if _, blocker, err := mgr.MoveBlocker(ag.ID); err != nil || blocker != nil {
		t.Fatalf("blocker = %+v, %v", blocker, err)
	}
}
