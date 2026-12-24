//go:build !js

package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newTestManager(t *testing.T) (*Manager, *store.Store) {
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
	return mgr, st
}

func TestBackgroundWorkStoreKeepsIdentityAcrossApplies(t *testing.T) {
	var b backgroundWorkStore
	t0 := time.Unix(100, 0).UTC()
	if !b.apply("ag", []providers.BackgroundWorkInput{{ID: "t1", Kind: "shell", CanStop: true}, {ID: "heartbeat:x"}}, t0) {
		t.Fatal("first apply must report a change")
	}
	first := b.list("ag")
	if len(first) != 2 || first[0].StopToken == "" || first[1].ID != "provider:heartbeat:x" {
		t.Fatalf("unexpected inventory %+v", first)
	}
	if b.apply("ag", []providers.BackgroundWorkInput{{ID: "t1", Kind: "shell", CanStop: true}, {ID: "heartbeat:x"}}, t0.Add(time.Minute)) {
		t.Fatal("identical apply must not report a change")
	}
	b.apply("ag", []providers.BackgroundWorkInput{{ID: "t1", Kind: "shell", CanStop: true, Description: "watch"}}, t0.Add(time.Minute))
	next := b.list("ag")
	if len(next) != 1 || next[0].StartedAt != t0 || next[0].StopToken != first[0].StopToken {
		t.Fatalf("persisting item lost its start time or token: %+v", next)
	}
	if _, err := b.authorizeProviderStop("ag", "t1", "wrong"); !errors.Is(err, errBackgroundWorkGone) {
		t.Fatalf("stale token must be rejected, got %v", err)
	}
	if id, err := b.authorizeProviderStop("ag", "t1", first[0].StopToken); err != nil || id != "t1" {
		t.Fatalf("authorize = %q, %v", id, err)
	}
	if !b.apply("ag", nil, t0) || len(b.list("ag")) != 0 {
		t.Fatal("empty apply must clear the provider contribution")
	}
}

func TestDaemonBackgroundWorkStopAndRemove(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	if err := mgr.SetDaemonBackgroundWork(DaemonBackgroundWork{
		AgentID: ag.ID, Namespace: "heartbeat", ID: "hb1", Kind: protocol.BackgroundWorkKindHeartbeat, Description: "Nightly check", Idle: true,
		Stop: func(context.Context) error { stopped = true; return nil },
	}); err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get(ag.ID)
	if len(snap.BackgroundWork) != 1 || snap.BackgroundWork[0].ID != "heartbeat:hb1" || !snap.BackgroundWork[0].Idle {
		t.Fatalf("heartbeat not published on the snapshot: %+v", snap.BackgroundWork)
	}
	if backgroundWorkKeepsBusy(snap.BackgroundWork) {
		t.Fatal("an idle heartbeat must not keep the agent busy")
	}
	item := snap.BackgroundWork[0]
	if err := mgr.StopBackgroundWork(context.Background(), protocol.BackgroundWorkStopRequest{AgentID: ag.ID, ItemID: item.ID, StopToken: "stale"}); err == nil {
		t.Fatal("stop with a stale token must fail")
	}
	if err := mgr.StopBackgroundWork(context.Background(), protocol.BackgroundWorkStopRequest{AgentID: ag.ID, ItemID: item.ID, StopToken: item.StopToken}); err != nil {
		t.Fatal(err)
	}
	snap, _ = mgr.Get(ag.ID)
	if !stopped || len(snap.BackgroundWork) != 0 {
		t.Fatalf("stop did not run or item lingered: stopped=%v items=%+v", stopped, snap.BackgroundWork)
	}
}

func TestProviderSubagentUpsertIsStickyAndTimelineReplacesByID(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	var streamed []protocol.AgentStreamEvent
	unsub := mgr.Subscribe("t", Listener{OnStreamEvent: func(ev protocol.AgentStreamEvent) {
		if ev.Type == protocol.StreamSubagentTimeline {
			streamed = append(streamed, ev)
		}
	}})
	defer unsub()
	r := &agentReporter{m: mgr, agentID: ag.ID, provider: "claude"}
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "toolu_1", Title: "Explore", Description: "Map the repo", Status: protocol.ProviderSubagentRunning, ToolCallID: "toolu_1"})
	// A presentation-only upsert must neither blank fields nor revert the status.
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "toolu_1", Subtitle: "sonnet"})
	call := protocol.TimelineItem{Type: protocol.TimelineToolCall, ID: "c1", CallID: "c1", ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "toolu_1", Item: &call})
	call.ToolStatus = protocol.ToolCallCompleted
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "toolu_1", Item: &call})
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentTimeline, ID: "toolu_1", Item: &protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: "m1", Text: "done"}})
	r.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "toolu_1", Status: protocol.ProviderSubagentCompleted})

	subs, err := mgr.ListProviderSubagents(protocol.ProviderSubagentListRequest{ParentAgentID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 {
		t.Fatalf("want 1 subagent, got %+v", subs)
	}
	s := subs[0]
	if s.Title != "Explore" || s.Description != "Map the repo" || s.Subtitle != "sonnet" || s.Status != protocol.ProviderSubagentCompleted || s.Provider != "claude" || s.ParentAgentID != ag.ID {
		t.Fatalf("unexpected descriptor %+v", s)
	}
	tl, err := mgr.FetchProviderSubagentTimeline(protocol.ProviderSubagentTimelineRequest{ParentAgentID: ag.ID, SubagentID: "toolu_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Rows) != 2 || tl.Rows[0].Item.ToolStatus != protocol.ToolCallCompleted || tl.Rows[1].Item.Text != "done" {
		t.Fatalf("child timeline must replace the tool row in place: %+v", tl.Rows)
	}
	if len(streamed) != 3 || streamed[0].SubagentID != "toolu_1" || streamed[1].Row.Sequence != streamed[0].Row.Sequence {
		t.Fatalf("unexpected subagent stream events: %+v", streamed)
	}
	parentRows, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{AgentID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(parentRows.Rows) != 0 {
		t.Fatalf("child rows leaked into the parent timeline: %+v", parentRows.Rows)
	}

	if _, err := mgr.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentAgentID: ag.ID, SubagentIDs: []string{"toolu_1"}}); err != nil {
		t.Fatal(err)
	}
	if subs, _ := mgr.ListProviderSubagents(protocol.ProviderSubagentListRequest{ParentAgentID: ag.ID}); len(subs) != 0 {
		t.Fatalf("dismissed subagent still listed: %+v", subs)
	}
	if subs, _ := mgr.ListProviderSubagents(protocol.ProviderSubagentListRequest{ParentAgentID: ag.ID, IncludeDismissed: true}); len(subs) != 1 {
		t.Fatal("dismissed subagent must stay reachable with IncludeDismissed")
	}
}

func TestSubagentChangesLeaveEarlierSnapshotsAlone(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	set := func(id string, status protocol.ProviderSubagentStatus) {
		mgr.applyProviderSubagent(ag.ID, "claude", providers.SubagentEvent{Type: providers.SubagentUpsert, ID: id, Status: status})
	}
	set("s1", protocol.ProviderSubagentRunning)
	set("s2", protocol.ProviderSubagentRunning)
	running, _ := mgr.Get(ag.ID)
	set("s1", protocol.ProviderSubagentCompleted)
	if got := running.ProviderSubagents[0].Status; got != protocol.ProviderSubagentRunning {
		t.Fatalf("an earlier snapshot changed to %q", got)
	}

	finished, _ := mgr.Get(ag.ID)
	// The running one refuses the request, which must not hide the finished one either.
	if _, err := mgr.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentAgentID: ag.ID, SubagentIDs: []string{"s1", "s2"}}); err == nil {
		t.Fatal("a running subagent must not be dismissable")
	}
	if now, _ := mgr.Get(ag.ID); now.ProviderSubagents[0].Dismissed {
		t.Fatal("a refused request dismissed a subagent")
	}
	if _, err := mgr.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentAgentID: ag.ID, SubagentIDs: []string{"s1"}}); err != nil {
		t.Fatal(err)
	}
	if finished.ProviderSubagents[0].Dismissed {
		t.Fatal("dismissing changed an earlier snapshot")
	}
}

func TestDismissRejectsRunningSubagent(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	mgr.applyProviderSubagent(ag.ID, "claude", providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "s1", Status: protocol.ProviderSubagentRunning})
	if _, err := mgr.DismissProviderSubagents(protocol.ProviderSubagentDismissRequest{ParentAgentID: ag.ID, SubagentIDs: []string{"s1"}}); err == nil {
		t.Fatal("a running subagent must not be dismissable")
	}
}

func TestDetachAndArchiveFinishedSubagents(t *testing.T) {
	mgr, _ := newTestManager(t)
	dir := t.TempDir()
	parent, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: dir, Config: protocol.AgentConfig{Provider: "demo"}})
	done, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: dir, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "done child"}})
	busy, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: dir, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "busy child"}})
	detached, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: dir, Config: protocol.AgentConfig{Provider: "demo", ParentAgentID: parent.ID, Title: "detached child"}})
	if err := mgr.SetDaemonBackgroundWork(DaemonBackgroundWork{AgentID: busy.ID, Namespace: "watch", ID: "w", Kind: "monitor", Stop: func(context.Context) error { return nil }}); err != nil {
		t.Fatal(err)
	}
	mgr.applyProviderSubagent(parent.ID, "claude", providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "finished", Status: protocol.ProviderSubagentFailed})
	mgr.applyProviderSubagent(parent.ID, "claude", providers.SubagentEvent{Type: providers.SubagentUpsert, ID: "running", Status: protocol.ProviderSubagentRunning})

	if _, err := mgr.Detach(parent.ID); err == nil {
		t.Fatal("detaching a top-level agent must fail")
	}
	d, err := mgr.Detach(detached.ID)
	if err != nil || d.ParentAgentID != "" {
		t.Fatalf("detach = %+v, %v", d, err)
	}

	res, err := mgr.ArchiveFinishedSubagents(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ArchivedAgentIDs) != 1 || res.ArchivedAgentIDs[0] != done.ID {
		t.Fatalf("only the finished child without background work may be archived: %+v", res)
	}
	if len(res.DismissedSubagentIDs) != 1 || res.DismissedSubagentIDs[0] != "finished" {
		t.Fatalf("only finished provider subagents may be dismissed: %+v", res)
	}
	if s, _ := mgr.Get(detached.ID); s.Archived {
		t.Fatal("a detached agent is no longer a child and must not be archived")
	}
	if s, _ := mgr.Get(busy.ID); s.Archived {
		t.Fatal("a child with background work must not be archived")
	}
}

func TestSettleRecoveredRuntimeClearsLiveState(t *testing.T) {
	a := protocol.AgentSnapshot{
		BackgroundWork:    []protocol.BackgroundWorkItem{{ID: "x"}},
		ProviderSubagents: []protocol.ProviderSubagent{{ID: "r", Status: protocol.ProviderSubagentRunning}, {ID: "c", Status: protocol.ProviderSubagentCompleted}},
	}
	if !settleRecoveredRuntime(&a, false) {
		t.Fatal("expected a change")
	}
	if a.BackgroundWork != nil || a.ProviderSubagents[0].Status != protocol.ProviderSubagentFailed || a.ProviderSubagents[1].Status != protocol.ProviderSubagentCompleted {
		t.Fatalf("unexpected settle result %+v", a)
	}
	if settleRecoveredRuntime(&a, false) {
		t.Fatal("settling twice must be a no-op")
	}
}

func TestSettleRecoveredRuntimeKeepsTheStateOfALiveSession(t *testing.T) {
	a := protocol.AgentSnapshot{
		BackgroundWork:    []protocol.BackgroundWorkItem{{ID: "x"}},
		ProviderSubagents: []protocol.ProviderSubagent{{ID: "r", Status: protocol.ProviderSubagentRunning}},
	}
	settleRecoveredRuntime(&a, true)
	if a.ProviderSubagents[0].Status != protocol.ProviderSubagentRunning {
		t.Fatalf("a subagent of a session that survived the restart is %s", a.ProviderSubagents[0].Status)
	}
	// The session reports its background work again.
	if a.BackgroundWork != nil {
		t.Fatalf("unexpected background work %+v", a.BackgroundWork)
	}
}

func TestDemoBackgroundWorkEndToEnd(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}, Prompt: "Run the tests in the background"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil || res.TimedOut {
		t.Fatalf("wait: %+v %v", res, err)
	}
	snap, _ := mgr.Get(ag.ID)
	if len(snap.BackgroundWork) != 1 || snap.BackgroundWork[0].ID != "demo-watch" || !snap.BackgroundWork[0].CanStop {
		t.Fatalf("background work must outlive the turn: %+v", snap.BackgroundWork)
	}
	if len(snap.ProviderSubagents) != 1 || snap.ProviderSubagents[0].Status != protocol.ProviderSubagentCompleted {
		t.Fatalf("demo subagent not tracked: %+v", snap.ProviderSubagents)
	}
	tl, err := mgr.FetchProviderSubagentTimeline(protocol.ProviderSubagentTimelineRequest{ParentAgentID: ag.ID, SubagentID: snap.ProviderSubagents[0].ID})
	if err != nil || len(tl.Rows) != 3 {
		t.Fatalf("demo subagent timeline: %+v %v", tl.Rows, err)
	}
	item := snap.BackgroundWork[0]
	if err := mgr.StopBackgroundWork(ctx, protocol.BackgroundWorkStopRequest{AgentID: ag.ID, ItemID: item.ID, StopToken: item.StopToken}); err != nil {
		t.Fatal(err)
	}
	if snap, _ = mgr.Get(ag.ID); len(snap.BackgroundWork) != 0 {
		t.Fatalf("stopped work still listed: %+v", snap.BackgroundWork)
	}

	// Deleting the agent drops its subagent transcripts.
	if err := mgr.Delete(ag.ID); err != nil {
		t.Fatal(err)
	}
	rows, _, _, err := mgr.store.FetchProviderSubagentTimeline(ag.ID, tl.SubagentID, 0, 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("subagent rows survived delete: %d %v", len(rows), err)
	}
}

func TestAutonomousTurnRunsWhenIdleOnly(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, _ := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
	r := &agentReporter{m: mgr, agentID: ag.ID, provider: "demo"}
	_, sink, done, ok := r.StartAutonomousTurn()
	if !ok {
		t.Fatal("an idle agent must accept an autonomous turn")
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.AgentStatusRunning {
		t.Fatalf("autonomous turn must mark the agent running, got %s", snap.Status)
	}
	if _, _, _, ok := r.StartAutonomousTurn(); ok {
		t.Fatal("a running agent must reject a second autonomous turn")
	}
	sink.OnAssistantDelta("background task finished")
	done(providers.TurnResult{LastText: "background task finished"}, nil)
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.AgentStatusIdle {
		t.Fatalf("autonomous turn must settle the agent, got %s", snap.Status)
	}
	tl, _ := mgr.FetchTimeline(protocol.FetchTimelineRequest{AgentID: ag.ID})
	if len(tl.Rows) != 1 || tl.Rows[0].Item.Text != "background task finished" {
		t.Fatalf("autonomous output not recorded: %+v", tl.Rows)
	}
}
