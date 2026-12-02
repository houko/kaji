//go:build !js

package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm/kaji/pkg/daemon/providers"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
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

func waitPermission(t *testing.T, ch <-chan protocol.AgentPermissionRequest) protocol.AgentPermissionRequest {
	t.Helper()
	select {
	case p := <-ch:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for permission request")
	}
	return protocol.AgentPermissionRequest{}
}

func subscribePermissions(t *testing.T, mgr *Manager) <-chan protocol.AgentPermissionRequest {
	t.Helper()
	ch := make(chan protocol.AgentPermissionRequest, 4)
	unsub := mgr.Subscribe(t.Name(), Listener{
		OnStreamEvent: func(ev protocol.AgentStreamEvent) {
			if ev.Type == protocol.StreamPermissionRequested && ev.Permission != nil {
				ch <- *ev.Permission
			}
		},
	})
	t.Cleanup(unsub)
	return ch
}

func toolOutputs(t *testing.T, mgr *Manager, agentID string) []string {
	t.Helper()
	tl, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{AgentID: agentID})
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
	ag, err := mgr.Create(protocol.CreateAgentRequest{
		Cwd:    t.TempDir(),
		Config: protocol.AgentConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		AgentID:      ag.ID,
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
	ag, err := mgr.Create(protocol.CreateAgentRequest{
		Cwd:    t.TempDir(),
		Config: protocol.AgentConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		AgentID:      ag.ID,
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
	ag, err := mgr.Create(protocol.CreateAgentRequest{
		Cwd:    t.TempDir(),
		Config: protocol.AgentConfig{Provider: "demo"},
		Prompt: "run shell check with permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	perm := waitPermission(t, perms)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{
		AgentID:      ag.ID,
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
	if res.Agent.Status != protocol.AgentStatusIdle {
		t.Fatalf("expected idle after interrupt, got %s", res.Agent.Status)
	}
	if strings.Contains(res.LastMessage, "Analysis for") {
		t.Fatalf("turn should have been interrupted before the final summary, got %q", res.LastMessage)
	}
}

func TestUpdateMergesLabels(t *testing.T) {
	mgr := newOpsTestManager(t)
	ag, err := mgr.Create(protocol.CreateAgentRequest{
		Cwd:    t.TempDir(),
		Config: protocol.AgentConfig{Provider: "demo", Labels: map[string]string{"team": "core", "tier": "1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	upd, err := mgr.Update(protocol.UpdateAgentRequest{AgentID: ag.ID, Labels: map[string]string{"tier": "", "owner": "ops"}})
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
	parent, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := mgr.Create(protocol.CreateAgentRequest{Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	snap, prev, err := mgr.Detach(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if prev != parent.ID || snap.ParentAgentID != "" {
		t.Fatalf("prev=%q parent=%q", prev, snap.ParentAgentID)
	}
	if subs := mgr.ListSubagents(parent.ID); len(subs) != 0 {
		t.Fatalf("parent still lists %d subagents", len(subs))
	}
	again, prev, err := mgr.Detach(child.ID)
	if err != nil || prev != "" || again.ParentAgentID != "" {
		t.Fatalf("second detach should be a no-op: prev=%q err=%v", prev, err)
	}
	if _, _, err := mgr.Detach("ag-missing"); err == nil {
		t.Fatal("expected error for unknown agent")
	}
}

func TestReloadInterruptsRunningTurnAndRestoresAgent(t *testing.T) {
	mgr := newOpsTestManager(t)
	perms := subscribePermissions(t, mgr)
	ag, err := mgr.Create(protocol.CreateAgentRequest{
		Cwd:    t.TempDir(),
		Config: protocol.AgentConfig{Provider: "demo"},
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
	if snap.Status != protocol.AgentStatusIdle || snap.Archived || len(snap.PendingPermissions) != 0 || snap.AttentionRequired {
		t.Fatalf("unexpected snapshot after reload: status=%s archived=%v perms=%d attention=%v", snap.Status, snap.Archived, len(snap.PendingPermissions), snap.AttentionRequired)
	}
	if size == 0 {
		t.Fatal("expected the existing timeline to be kept")
	}

	// A reloaded agent accepts a new prompt and finishes it.
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "summarize"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent.Status != protocol.AgentStatusIdle || !strings.Contains(res.LastMessage, "Analysis for") {
		t.Fatalf("status=%s last=%q", res.Agent.Status, res.LastMessage)
	}

	if _, _, err := mgr.Reload(context.Background(), "ag-missing"); err == nil {
		t.Fatal("expected error for unknown agent")
	}
}

func TestMergeLabelsDropsEmptyResult(t *testing.T) {
	if got := mergeLabels(map[string]string{"a": "1"}, map[string]string{"a": ""}); got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}
