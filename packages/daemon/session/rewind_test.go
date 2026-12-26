//go:build !js

package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// recordingProvider answers each prompt with a fixed reply and records what Kaji sent it.
type recordingProvider struct {
	mu        sync.Mutex
	id        string
	turns     []providers.TurnRequest
	sessionN  int
	rewinds   []providers.RewindRequest
	rewindErr error
}

func (p *recordingProvider) ID() string { return p.id }
func (p *recordingProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: p.id, Status: protocol.ProviderStatusReady, Enabled: true}
}
func (p *recordingProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsSessionPersistence: true}
}
func (p *recordingProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *recordingProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.turns = append(p.turns, req)
	handle := req.Resume
	if handle == nil {
		p.sessionN++
		handle = &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: fmt.Sprintf("session-%d", p.sessionN)}
	}
	p.mu.Unlock()
	sink.OnAssistantDelta("reply")
	return providers.TurnResult{Persistence: handle}, nil
}

func (p *recordingProvider) lastTurn() providers.TurnRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.turns[len(p.turns)-1]
}

// rewindingProvider adds a native conversation rewind to recordingProvider.
type rewindingProvider struct{ recordingProvider }

func (p *rewindingProvider) RewindConversation(ctx context.Context, req providers.RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rewinds = append(p.rewinds, req)
	if p.rewindErr != nil {
		return nil, p.rewindErr
	}
	return &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: req.ProviderSession.ProviderSessionID + "-rewound"}, nil
}

func newRewindTestManager(t *testing.T, provs ...providers.Provider) (*Manager, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	for _, p := range provs {
		reg.Register(p)
	}
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr, st
}

// runTurns creates a session and runs one turn per prompt, waiting for each to finish.
func runTurns(t *testing.T, mgr *Manager, provider string, prompts ...string) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: provider, Title: "Demo agent"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prompts {
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: p}); err != nil {
			t.Fatal(err)
		}
		waitTurnFinished(t, mgr, ag.ID)
	}
	snap, _ := mgr.Get(ag.ID)
	return snap
}

func waitTurnFinished(t *testing.T, mgr *Manager, sessionID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, sessionID)
	if err != nil || res.TimedOut {
		t.Fatalf("turn did not finish: %v", err)
	}
}

func activeRows(t *testing.T, mgr *Manager, sessionID string) []protocol.TimelineRow {
	t.Helper()
	rows, err := mgr.activeTimeline(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func userRow(t *testing.T, rows []protocol.TimelineRow, text string) protocol.TimelineRow {
	t.Helper()
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineUserMessage && r.Item.Text == text {
			return r
		}
	}
	t.Fatalf("no user row %q", text)
	return protocol.TimelineRow{}
}

func TestRewindConversationRewindsProviderSessionNatively(t *testing.T) {
	prov := &rewindingProvider{recordingProvider{id: "native"}}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "native", "one", "two", "three")

	target := userRow(t, activeRows(t, mgr, ag.ID), "two")
	rewound, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"})
	if err != nil {
		t.Fatal(err)
	}
	if len(prov.rewinds) != 1 {
		t.Fatalf("expected one native rewind, got %d", len(prov.rewinds))
	}
	got := prov.rewinds[0]
	if got.DropTurns != 2 || got.TargetText != "two" || got.ProviderSession.ProviderSessionID != "session-1" || got.Mode != "conversation" {
		t.Fatalf("unexpected rewind request: %+v", got)
	}
	if rewound.Persistence == nil || rewound.Persistence.ProviderSessionID != "session-1-rewound" {
		t.Fatalf("expected the rewound session handle, got %+v", rewound.Persistence)
	}
	if rewound.Labels[handoffPendingLabel] != "" {
		t.Fatal("a native rewind must not seed a chat-history handoff")
	}
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineUserMessage && r.Item.Text != "one" {
			t.Fatalf("prompt %q should have been retired", r.Item.Text)
		}
	}

	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "four"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	next := prov.lastTurn()
	if next.Prompt != "four" || next.Resume == nil || next.Resume.ProviderSessionID != "session-1-rewound" {
		t.Fatalf("next turn should resume the rewound session with the bare prompt, got prompt=%q resume=%+v", next.Prompt, next.Resume)
	}
}

func TestRewindConversationFallsBackToSeededSession(t *testing.T) {
	cases := []struct {
		name string
		prov providers.Provider
	}{
		{"without native rewind", &recordingProvider{id: "plain"}},
		{"native rewind fails", &rewindingProvider{recordingProvider{id: "plain", rewindErr: errors.New("transcript missing")}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, _ := newRewindTestManager(t, tc.prov)
			ag := runTurns(t, mgr, "plain", "one", "two")
			target := userRow(t, activeRows(t, mgr, ag.ID), "two")

			rewound, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"})
			if err != nil {
				t.Fatal(err)
			}
			if rewound.Persistence != nil {
				t.Fatalf("the provider session still remembers the removed turn; expected it dropped, got %+v", rewound.Persistence)
			}
			if rewound.Labels[handoffPendingLabel] != "true" {
				t.Fatal("expected a pending chat-history handoff")
			}

			if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "again"}); err != nil {
				t.Fatal(err)
			}
			waitTurnFinished(t, mgr, ag.ID)
			var turn providers.TurnRequest
			switch p := tc.prov.(type) {
			case *recordingProvider:
				turn = p.lastTurn()
			case *rewindingProvider:
				turn = p.lastTurn()
			}
			if turn.Resume != nil {
				t.Fatalf("expected a new provider session, got %+v", turn.Resume)
			}
			if !strings.HasPrefix(turn.Prompt, "<chat-history-summary>") || !strings.Contains(turn.Prompt, "[User] one") || !strings.Contains(turn.Prompt, "[Assistant] reply") || strings.Contains(turn.Prompt, "[User] two") || !strings.HasSuffix(turn.Prompt, "again") {
				t.Fatalf("unexpected seeded prompt:\n%s", turn.Prompt)
			}
			after, _ := mgr.Get(ag.ID)
			if after.Labels[handoffPendingLabel] != "" {
				t.Fatal("the handoff should be settled once a turn delivered it")
			}
		})
	}
}

func TestRewindInsideTurnSkipsNativeRewind(t *testing.T) {
	prov := &rewindingProvider{recordingProvider{id: "native"}}
	mgr, st := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "native")
	if out, err := exec.Command("git", "init", ag.Cwd).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s (%v)", out, err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)

	// The turn replied, then ran a tool. Keeping the reply but cutting the tool call cannot be expressed as whole provider turns.
	var reply protocol.TimelineRow
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineAssistantMessage {
			reply = r
		}
	}
	if _, err := st.AppendTimelineRow(ag.ID, ag.Epoch, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted}); err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: reply.Sequence, Mode: "files"}); err != nil {
		t.Fatal(err)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Persistence == nil || len(prov.rewinds) != 0 || len(activeRows(t, mgr, ag.ID)) != 3 {
		t.Fatal("a files-only rewind must leave the conversation and provider session alone")
	}

	rewound, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: reply.Sequence, Mode: "conversation"})
	if err != nil {
		t.Fatal(err)
	}
	if len(prov.rewinds) != 0 {
		t.Fatal("a cut inside a turn must not be sent to the provider")
	}
	if rewound.Persistence != nil || rewound.Labels[handoffPendingLabel] != "true" {
		t.Fatalf("expected a seeded new session, got persistence=%+v labels=%v", rewound.Persistence, rewound.Labels)
	}
}

func TestRewindRejectsRetiredTargetAndUnknownMode(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	ag := runTurns(t, mgr, "plain", "one", "two")
	target := userRow(t, activeRows(t, mgr, ag.ID), "two")
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "sideways"}); err == nil {
		t.Fatal("expected an unknown mode to be rejected")
	}
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence}); err == nil {
		t.Fatal("expected a retired rewind target to be rejected")
	}
}

func TestPlanConversationCutCountsTurnsNotSteers(t *testing.T) {
	row := func(seq int64, typ protocol.TimelineItemType, id, text string) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: typ, ID: id, Text: text}}
	}
	rows := []protocol.TimelineRow{
		row(1, protocol.TimelineUserMessage, "msg-1", "one"),
		row(2, protocol.TimelineAssistantMessage, "asst-1", "reply"),
		row(3, protocol.TimelineUserMessage, "msg-2", "two"),
		row(4, protocol.TimelineUserMessage, "steer-1", "[Steer] faster"),
		row(5, protocol.TimelineAssistantMessage, "asst-2", "reply"),
		row(6, protocol.TimelineError, "", "boom"),
		row(7, protocol.TimelineUserMessage, "msg-3", "three"),
	}
	plan := planConversationCut(rows, 2)
	if plan.dropTurns != 2 || plan.targetText != "two" || plan.partialTurn || plan.crossesSwitch || len(plan.kept) != 2 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	// Cutting at the steer keeps turn two's prompt but not its whole turn.
	if plan := planConversationCut(rows, 3); !plan.partialTurn || plan.dropTurns != 1 {
		t.Fatalf("expected a partial cut dropping one turn, got %+v", plan)
	}
	switched := append(append([]protocol.TimelineRow(nil), rows...), row(8, protocol.TimelineProviderSwitch, "", "switch"))
	if plan := planConversationCut(switched, 2); !plan.crossesSwitch || plan.native() {
		t.Fatalf("expected a cut across a provider switch, got %+v", plan)
	}
}

func TestForkSeedsChatHistoryAndSurvivesRestart(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, st := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "plain", "one", "two")

	var firstReply protocol.TimelineRow
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineAssistantMessage {
			firstReply = r
			break
		}
	}
	if _, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID, AtSequence: 9999}); err == nil {
		t.Fatal("expected a fork at an unknown position to fail")
	}
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID, AtSequence: firstReply.Sequence})
	if err != nil {
		t.Fatal(err)
	}
	if forked.Persistence != nil || forked.Labels[handoffPendingLabel] != "true" || forked.ParentSessionID != ag.ID {
		t.Fatalf("unexpected fork snapshot: %+v", forked)
	}
	if rows := activeRows(t, mgr, forked.ID); len(rows) != 2 || forked.LastSequence != rows[len(rows)-1].Sequence {
		t.Fatalf("expected the fork to copy 2 rows and track its last sequence, got %d rows, last=%d", len(rows), forked.LastSequence)
	}

	// A daemon restart rebuilds the handoff from the fork's own timeline.
	restarted, err := NewManager(st, mgr.getRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.SendMessage(protocol.SendSessionMessageRequest{SessionID: forked.ID, Text: "continue"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, restarted, forked.ID)
	turn := prov.lastTurn()
	if turn.Resume != nil || !strings.Contains(turn.Prompt, "[User] one") || strings.Contains(turn.Prompt, "[User] two") || !strings.HasSuffix(turn.Prompt, "continue") {
		t.Fatalf("unexpected first fork prompt:\n%s", turn.Prompt)
	}
}

func TestForkSeedsSourceMetadata(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "plain", "one")
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: forked.ID, Text: "next"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, forked.ID)
	prompt := prov.lastTurn().Prompt
	if !strings.Contains(prompt, "Chat history from a previous Kaji session.") || !strings.Contains(prompt, "Source session: Demo agent") || !strings.Contains(prompt, "Source directory: ") {
		t.Fatalf("expected fork metadata in the seeded prompt:\n%s", prompt)
	}
}

// blockingRewinder holds its native rewind until release is closed.
type blockingRewinder struct {
	recordingProvider
	started chan struct{}
	release chan struct{}
}

func (p *blockingRewinder) RewindConversation(ctx context.Context, req providers.RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	close(p.started)
	<-p.release
	return &protocol.SessionPersistenceHandle{Provider: p.id, ProviderSessionID: req.ProviderSession.ProviderSessionID + "-rewound"}, nil
}

func TestPromptSentDuringRewindWaitsForRewoundSession(t *testing.T) {
	prov := &blockingRewinder{recordingProvider: recordingProvider{id: "slow"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "slow", "one", "two")
	target := userRow(t, activeRows(t, mgr, ag.ID), "two")

	rewindErr := make(chan error, 1)
	go func() {
		_, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"})
		rewindErr <- err
	}()
	<-prov.started

	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"}); err == nil {
		t.Fatal("a second rewind of the same session should be refused while one is in progress")
	}
	queued, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "three"})
	if err != nil {
		t.Fatal(err)
	}
	if queued.Status == protocol.SessionStatusRunning || len(queued.QueuedMessages) != 1 {
		t.Fatalf("a prompt sent during a rewind should be queued, got status=%s queued=%d", queued.Status, len(queued.QueuedMessages))
	}

	close(prov.release)
	if err := <-rewindErr; err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	turn := prov.lastTurn()
	if turn.Prompt != "three" || turn.Resume == nil || turn.Resume.ProviderSessionID != "session-1-rewound" {
		t.Fatalf("the queued prompt should run on the rewound session, got prompt=%q resume=%+v", turn.Prompt, turn.Resume)
	}
	if snap, _ := mgr.Get(ag.ID); len(snap.QueuedMessages) != 0 {
		t.Fatalf("expected the queue to drain, got %d", len(snap.QueuedMessages))
	}
	var prompts []string
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineUserMessage {
			prompts = append(prompts, r.Item.Text)
		}
	}
	if strings.Join(prompts, ",") != "one,three" {
		t.Fatalf("unexpected active prompts %v", prompts)
	}
}

func TestHandoffLabelChangeDoesNotMutateEarlierSnapshots(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "plain", "one")
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := mgr.Get(forked.ID)
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: forked.ID, Text: "continue"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, forked.ID)
	after, _ := mgr.Get(forked.ID)
	if after.Labels[handoffPendingLabel] != "" {
		t.Fatal("the delivered handoff should be cleared")
	}
	if before.Labels[handoffPendingLabel] != "true" {
		t.Fatal("clearing the handoff changed a snapshot handed out earlier")
	}
}

// Outside a Git repository there is no checkpoint, and saying the files were restored would be wrong.
func TestRewindFilesWithoutCheckpointChangesNothing(t *testing.T) {
	prov := &rewindingProvider{recordingProvider{id: "native"}}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "native", "first", "second")
	before := activeRows(t, mgr, ag.ID)
	target := userRow(t, before, "second")
	for _, mode := range []string{"files", "both"} {
		_, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: mode})
		if err == nil || !strings.Contains(err.Error(), "no file checkpoint") {
			t.Fatalf("mode %s: error = %v", mode, err)
		}
	}
	if after := activeRows(t, mgr, ag.ID); len(after) != len(before) || len(prov.rewinds) != 0 {
		t.Fatalf("a refused rewind changed the conversation: %d rows, had %d; %d provider rewinds", len(after), len(before), len(prov.rewinds))
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	if out, err := exec.Command("git", "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s (%v)", out, err)
	}
}

// A rewind that cannot be done must not cost the running turn or send the queue.
func TestRefusedRewindLeavesTheRunningTurnAlone(t *testing.T) {
	mgr, sp, _ := newOrchestrationManager(t)
	ag := runTurns(t, mgr, "scripted", "first")
	first := userRow(t, activeRows(t, mgr, ag.ID), "first")
	waitStarted(t, sp, ag.ID)
	sp.gate(ag.ID)
	for _, text := range []string{"long work", "queued"} {
		if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	waitStarted(t, sp, ag.ID)
	before, _ := mgr.Get(ag.ID)
	for _, req := range []protocol.RewindSessionRequest{
		{SessionID: ag.ID, ToSequence: 9999, Mode: "conversation"},
		{SessionID: ag.ID, ToSequence: first.Sequence, Mode: "files"},
	} {
		if _, err := mgr.Rewind(req); err == nil {
			t.Fatalf("rewind %+v must be refused", req)
		}
		after, _ := mgr.Get(ag.ID)
		if after.Status != protocol.SessionStatusRunning || after.ActiveTurnID != before.ActiveTurnID || len(after.QueuedMessages) != 1 {
			t.Fatalf("a refused rewind left status %s, turn %s (was %s) and %d queued messages", after.Status, after.ActiveTurnID, before.ActiveTurnID, len(after.QueuedMessages))
		}
	}
	sp.release(ag.ID)
	waitSettled(t, mgr, ag.ID)
}

func TestMovedSessionCannotBeRewoundOrGivenAGoal(t *testing.T) {
	prov := &rewindingProvider{recordingProvider{id: "native"}}
	mgr, _ := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "native", "one", "two")
	if _, err := mgr.EndMove(ag.ID, protocol.SessionMoveLink("s1", "a1"), "Build Server"); err != nil {
		t.Fatal(err)
	}
	before := activeRows(t, mgr, ag.ID)
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: before[0].Sequence}); !errors.Is(err, ErrSessionMoved) {
		t.Fatalf("rewind of a moved session: %v", err)
	}
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "finish"}); !errors.Is(err, ErrSessionMoved) {
		t.Fatalf("goal for a moved session: %v", err)
	}
	if after := activeRows(t, mgr, ag.ID); len(after) != len(before) {
		t.Fatalf("the history was cut from %d to %d rows", len(before), len(after))
	}
}

// The checkpoint of a later turn holds that turn's files, not those of the turn that was asked for.
func TestRewindFilesRefusesATurnWithoutItsOwnCheckpoint(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	ag := runTurns(t, mgr, "plain", "one")
	gitInit(t, ag.Cwd)
	file := filepath.Join(ag.Cwd, "f.txt")
	if err := os.WriteFile(file, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "two"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if err := os.WriteFile(file, []byte("v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows := activeRows(t, mgr, ag.ID)
	_, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: userRow(t, rows, "one").Sequence, Mode: "files"})
	if b, _ := os.ReadFile(file); err == nil || !strings.Contains(err.Error(), "no file checkpoint") || string(b) != "v3" {
		t.Fatalf("rewind to the turn without a checkpoint: %v, the file holds %q", err, b)
	}
	if p, err := mgr.RewindPreview(protocol.RewindPreviewRequest{SessionID: ag.ID, ToSequence: userRow(t, rows, "one").Sequence}); err != nil || p.Unavailable != protocol.RewindNoCheckpoint {
		t.Fatalf("preview of the turn without a checkpoint: %+v, %v", p, err)
	}
	p, err := mgr.RewindPreview(protocol.RewindPreviewRequest{SessionID: ag.ID, ToSequence: userRow(t, rows, "two").Sequence})
	if err != nil || p.Unavailable != "" || p.FileCount != 1 || p.Files[0] != (protocol.RewindFile{Path: "f.txt", Additions: 1, Deletions: 1}) {
		t.Fatalf("preview of the second turn: %+v, %v", p, err)
	}
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: userRow(t, rows, "two").Sequence, Mode: "files"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "v2" {
		t.Fatalf("the file holds %q, want the files of the second turn", b)
	}
}

// A conversation can be continued elsewhere after its directory is gone, but no new one starts there.
func TestSessionWhoseDirectoryIsGone(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	dir := filepath.Join(t.TempDir(), "work")
	create := func(from *protocol.SessionPersistenceHandle) (protocol.SessionSnapshot, error) {
		return mgr.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "plain"}, ResumeFrom: from})
	}
	if _, err := create(nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("a session in a missing directory: %v", err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ag, err := create(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID}); err != nil {
		t.Fatalf("fork: %v", err)
	}
	if _, err := create(&protocol.SessionPersistenceHandle{Provider: "plain", ProviderSessionID: "old"}); err != nil {
		t.Fatalf("import: %v", err)
	}
}

func TestMessageQueuedDuringARewindKeepsItsSenderAndID(t *testing.T) {
	prov := &blockingRewinder{recordingProvider: recordingProvider{id: "slow"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, prov)
	sender := runTurns(t, mgr, "slow")
	ag := runTurns(t, mgr, "slow", "one", "two")
	target := userRow(t, activeRows(t, mgr, ag.ID), "two")
	rewindErr := make(chan error, 1)
	go func() {
		_, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"})
		rewindErr <- err
	}()
	<-prov.started
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "news", SourceSessionID: sender.ID, ClientMessageID: "cm-news"}); err != nil {
		t.Fatal(err)
	}
	close(prov.release)
	if err := <-rewindErr; err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if turn := prov.lastTurn(); !strings.Contains(turn.Prompt, "news") || !strings.Contains(turn.Prompt, sender.ID) {
		t.Fatalf("the session was not told who sent the message: %q", turn.Prompt)
	}
	found := false
	for _, r := range activeRows(t, mgr, ag.ID) {
		found = found || r.Item.ID == "cm-news" && r.Item.Type == protocol.TimelineToolCall && r.Item.Detail.SubAgentID == sender.ID
	}
	if !found {
		t.Fatalf("the conversation does not show the message as the sender's: %+v", activeRows(t, mgr, ag.ID))
	}
}

func TestForkAfterRewindPreservesSearchAndFilesParity(t *testing.T) {
	prov := &recordingProvider{id: "plain"}
	mgr, st := newRewindTestManager(t, prov)
	ag := runTurns(t, mgr, "plain", "alpha task", "retired task")

	target := userRow(t, activeRows(t, mgr, ag.ID), "retired task")
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"}); err != nil {
		t.Fatal(err)
	}
	// Append an active Edit tool call after the retired gap.
	if _, err := st.AppendTimelineRow(ag.ID, 2, protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		ID:         "tc-after",
		TurnID:     "turn-after",
		ToolName:   "Edit",
		ToolStatus: protocol.ToolCallCompleted,
		Detail: &protocol.ToolCallDetail{
			Type:     protocol.ToolDetailEdit,
			FilePath: filepath.Join(ag.Cwd, "pkg/forked.go"),
		},
	}); err != nil {
		t.Fatal(err)
	}

	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	rows := activeRows(t, mgr, forked.ID)
	if len(rows) != 3 || forked.LastSequence != 3 {
		t.Fatalf("forked rows=%d lastSeq=%d, want 3, 3", len(rows), forked.LastSequence)
	}
	hits, _, err := st.SearchText(store.SearchTextQuery{SessionIDs: []string{forked.ID}, Terms: []string{"alpha"}})
	if err != nil || len(hits) != 1 || hits[0].Seq != 1 {
		t.Fatalf("SearchText alpha = %+v, err=%v", hits, err)
	}
	retiredHits, _, err := st.SearchText(store.SearchTextQuery{SessionIDs: []string{forked.ID}, Terms: []string{"retired"}})
	if err != nil || len(retiredHits) != 0 {
		t.Fatalf("SearchText retired = %+v, err=%v", retiredHits, err)
	}
	files, err := st.SessionFiles(store.SessionFilesQuery{SessionIDs: []string{forked.ID}, Patterns: []string{"**/*.go", "*.go"}})
	if err != nil || len(files) != 1 || files[0].Path != "pkg/forked.go" || files[0].TurnSeq != 3 {
		t.Fatalf("SessionFiles = %+v, err=%v", files, err)
	}
}

func TestPlanConversationCutCountsTurnsNobodyTyped(t *testing.T) {
	row := func(seq int64, item protocol.TimelineItem) protocol.TimelineRow {
		return protocol.TimelineRow{Sequence: seq, Item: item}
	}
	prompt := func(seq int64, text string) protocol.TimelineRow {
		return row(seq, protocol.TimelineItem{Type: protocol.TimelineUserMessage, ID: "msg-" + text, Text: text})
	}
	plan := planConversationCut([]protocol.TimelineRow{
		prompt(1, "one"),
		prompt(2, "two"),
		row(3, protocol.TimelineItem{Type: protocol.TimelineUsageResumed}),
		row(4, protocol.TimelineItem{Type: protocol.TimelineGoalTurn}),
		row(5, protocol.TimelineItem{Type: protocol.TimelineModelBackup, FromProvider: "native", ToProvider: "native"}),
		row(6, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: sessionMessageCallPrefix + "1"}),
		row(7, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "call-1"}),
	}, 1)
	if plan.dropTurns != 5 || plan.targetText != "two" || !plan.native() {
		t.Fatalf("plan = %+v, want 5 dropped turns", plan)
	}
	for name, rows := range map[string][]protocol.TimelineRow{
		"a prompt sent again":                 {prompt(1, "one"), prompt(2, "two"), row(3, protocol.TimelineItem{Retry: &protocol.TurnRetry{}})},
		"a prompt the agent may not have got": {prompt(1, "one"), prompt(2, "two"), row(3, protocol.TimelineItem{Type: protocol.TimelinePromptCanceled})},
		"a new provider session":              {prompt(1, "one"), prompt(2, "two"), row(3, protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionHandoff}})},
	} {
		if plan := planConversationCut(rows, 1); plan.native() {
			t.Errorf("%s: plan = %+v, want a new session", name, plan)
		}
	}
	// The first prompt of a provider session brought the earlier conversation with it.
	seeded := []protocol.TimelineRow{prompt(1, "one"), row(2, protocol.TimelineItem{Type: protocol.TimelineProviderSwitch}), prompt(3, "two"), prompt(4, "three")}
	if plan := planConversationCut(seeded, 2); plan.native() {
		t.Errorf("a rewind to the prompt with the chat history = %+v, want a new session", plan)
	}
	if plan := planConversationCut(seeded, 3); !plan.native() {
		t.Errorf("a rewind to a later prompt = %+v, want a native one", plan)
	}
}

func TestRewindForgetsTheUsageLimitOfARemovedTurn(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := &limitProvider{Provider: providers.NewMockProvider(), failures: 1, resetAt: time.Now().Add(time.Hour)}
	mgr := newLimitManager(t, st, p)
	ag := runTurns(t, mgr, "limit-test", "one")
	if !ag.UsageLimit.WaitingForReset() {
		t.Fatalf("limit = %+v", ag.UsageLimit)
	}
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.Goal = &protocol.SessionGoal{Objective: "finish", Status: protocol.GoalUsageLimited}
	la.mu.Unlock()
	got, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: userRow(t, activeRows(t, mgr, ag.ID), "one").Sequence, Mode: "conversation"})
	if err != nil {
		t.Fatal(err)
	}
	if _, waits := mgr.PendingResume(ag.ID); waits || got.UsageLimit != nil || got.Goal.Status != protocol.GoalPaused {
		t.Fatalf("after the rewind: limit %+v, goal %+v", got.UsageLimit, got.Goal)
	}
}

// openToolProvider reports a tool call and runs until it is stopped.
type openToolProvider struct{ recordingProvider }

func (p *openToolProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	sink.OnAssistantDelta("looking")
	sink.OnToolCallStart("call-1", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."})
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

func TestForkOfARunningTurnShowsNothingInProgress(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &openToolProvider{recordingProvider{id: "open"}})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "open", Title: "Demo agent"}, Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	running := func(rows []protocol.TimelineRow) bool {
		return slices.ContainsFunc(rows, func(r protocol.TimelineRow) bool { return r.Item.Streaming || unfinishedTool(r.Item.ToolStatus) })
	}
	for deadline := time.Now().Add(5 * time.Second); !running(activeRows(t, mgr, ag.ID)); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the turn reported no tool call")
		}
	}
	forked, err := mgr.Fork(protocol.ForkSessionRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if rows := activeRows(t, mgr, forked.ID); len(rows) == 0 || running(rows) {
		t.Fatalf("rows of the fork = %+v", rows)
	}
	if !running(activeRows(t, mgr, ag.ID)) {
		t.Fatal("the fork settled the rows of the running turn")
	}
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
}
