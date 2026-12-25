//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gatedProvider holds each turn until release is closed.
type gatedProvider struct {
	recordingProvider
	started chan struct{}
	release chan struct{}
}

func (p *gatedProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	close(p.started)
	<-p.release
	return p.recordingProvider.RunTurn(ctx, req, sink)
}

// windowProvider reports a context window for its default model.
type windowProvider struct {
	recordingProvider
	window int
}

func (p *windowProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: p.id, Status: protocol.ProviderStatusReady, Enabled: true, Models: []protocol.AgentModelDefinition{
		{Provider: p.id, ID: "small", IsDefault: true, ContextWindowMaxTokens: p.window},
		{Provider: p.id, ID: "large", Aliases: []string{"big"}, ContextWindowMaxTokens: 1_000_000},
	}}
}

func switchProvider(t *testing.T, mgr *Manager, sessionID, provider string) protocol.SessionSnapshot {
	t.Helper()
	snap, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: sessionID, Provider: provider})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func sendAndWait(t *testing.T, mgr *Manager, sessionID, text string) {
	t.Helper()
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, sessionID)
}

func TestProviderSwitchParksAndResumesNativeSessions(t *testing.T) {
	alpha := &recordingProvider{id: "alpha"}
	beta := &recordingProvider{id: "beta"}
	mgr, st := newRewindTestManager(t, alpha, beta)
	ag := runTurns(t, mgr, "alpha", "one")

	toBeta := switchProvider(t, mgr, ag.ID, "beta")
	if toBeta.Persistence != nil || toBeta.Labels[handoffPendingLabel] != "true" {
		t.Fatalf("a provider without a parked session starts fresh with a full handoff, got persistence=%+v labels=%v", toBeta.Persistence, toBeta.Labels)
	}
	sendAndWait(t, mgr, ag.ID, "two")
	turn := beta.lastTurn()
	if turn.Resume != nil || !strings.HasPrefix(turn.Prompt, "<chat-history-summary>") || !strings.Contains(turn.Prompt, "[User] one") || !strings.HasSuffix(turn.Prompt, "two") {
		t.Fatalf("unexpected first beta turn: resume=%+v prompt:\n%s", turn.Resume, turn.Prompt)
	}

	// Switching back resumes alpha's own session and tells it only what happened while it was parked.
	toAlpha := switchProvider(t, mgr, ag.ID, "alpha")
	if toAlpha.Persistence == nil || toAlpha.Persistence.ProviderSessionID != "session-1" || !strings.HasPrefix(toAlpha.Labels[handoffPendingLabel], resumedHandoffPrefix) {
		t.Fatalf("expected alpha's parked session to be resumed, got persistence=%+v labels=%v", toAlpha.Persistence, toAlpha.Labels)
	}

	// The pending delta survives a daemon restart.
	restarted, err := NewManager(st, mgr.getRegistry())
	if err != nil {
		t.Fatal(err)
	}
	sendAndWait(t, restarted, ag.ID, "three")
	turn = alpha.lastTurn()
	if turn.Resume == nil || turn.Resume.ProviderSessionID != "session-1" {
		t.Fatalf("alpha should resume its parked session, got %+v", turn.Resume)
	}
	if strings.Contains(turn.Prompt, "[User] one") || !strings.Contains(turn.Prompt, "[User] two") || !strings.Contains(turn.Prompt, "since you last worked on it") || !strings.HasSuffix(turn.Prompt, "three") {
		t.Fatalf("expected a delta handoff of beta's turn only:\n%s", turn.Prompt)
	}
	if after, _ := restarted.Get(ag.ID); after.Labels[handoffPendingLabel] != "" {
		t.Fatal("the delivered delta should be settled")
	}

	// Beta's session was parked when alpha took over, so switching again resumes it with alpha's turn.
	switchProvider(t, restarted, ag.ID, "beta")
	sendAndWait(t, restarted, ag.ID, "four")
	turn = beta.lastTurn()
	if turn.Resume == nil || turn.Resume.ProviderSessionID != "session-1" || strings.Contains(turn.Prompt, "[User] two") || !strings.Contains(turn.Prompt, "[User] three") {
		t.Fatalf("expected beta to resume with alpha's turn only: resume=%+v prompt:\n%s", turn.Resume, turn.Prompt)
	}

	var switches []string
	for _, r := range activeRows(t, restarted, ag.ID) {
		if r.Item.Type == protocol.TimelineProviderSwitch {
			switches = append(switches, r.Item.Text)
		}
	}
	if len(switches) != 3 || !strings.Contains(switches[0], "chat history handed off") || !strings.Contains(switches[1], "earlier alpha session resumed") {
		t.Fatalf("unexpected switch rows %q", switches)
	}
}

func TestProviderSwitchDuringTurnWaitsForTheTurnToEnd(t *testing.T) {
	alpha := &gatedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	beta := &recordingProvider{id: "beta"}
	mgr, st := newRewindTestManager(t, alpha, beta)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha", Title: "Demo agent"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	<-alpha.started

	staged := switchProvider(t, mgr, ag.ID, "beta")
	if staged.Provider != "beta" || staged.Labels[providerSwitchFromLabel] != "alpha" || staged.Labels[handoffPendingLabel] != "" {
		t.Fatalf("a switch during a turn should be staged, got provider=%s labels=%v", staged.Provider, staged.Labels)
	}
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineProviderSwitch {
			t.Fatal("the switch must not take effect mid-turn")
		}
	}

	close(alpha.release)
	waitTurnFinished(t, mgr, ag.ID)
	after, _ := mgr.Get(ag.ID)
	if after.Persistence != nil || after.Labels[providerSwitchFromLabel] != "" || after.Labels[handoffPendingLabel] != "true" {
		t.Fatalf("the switch should apply when the turn ends, got persistence=%+v labels=%v", after.Persistence, after.Labels)
	}
	parked, ok, err := st.TakeParkedSession(ag.ID, "alpha")
	if err != nil || !ok || parked.Persistence.ProviderSessionID != "session-1" {
		t.Fatalf("expected the session alpha returned at the end of its turn to be parked, got %+v ok=%v err=%v", parked, ok, err)
	}
	// The session is idle a moment before the switch is recorded.
	var rows []protocol.TimelineRow
	waitFor(t, "the switch row", func() bool {
		rows = activeRows(t, mgr, ag.ID)
		return rows[len(rows)-1].Item.Type == protocol.TimelineProviderSwitch
	})
	if last := rows[len(rows)-1]; parked.ParkedSeq != rows[len(rows)-2].Sequence {
		t.Fatalf("expected the switch row after the turn and the parked session to have seen the whole turn, got last=%+v parkedSeq=%d", last.Item, parked.ParkedSeq)
	}

	sendAndWait(t, mgr, ag.ID, "two")
	if turn := beta.lastTurn(); turn.Resume != nil || !strings.Contains(turn.Prompt, "[Assistant] reply") || !strings.HasSuffix(turn.Prompt, "two") {
		t.Fatalf("beta should get the finished turn in its handoff:\n%s", turn.Prompt)
	}
}

func TestProviderSwitchBackDuringTurnCancelsStagedSwitch(t *testing.T) {
	alpha := &gatedProvider{recordingProvider: recordingProvider{id: "alpha"}, started: make(chan struct{}), release: make(chan struct{})}
	mgr, _ := newRewindTestManager(t, alpha, &recordingProvider{id: "beta"})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha", Title: "Demo agent"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	switchProvider(t, mgr, ag.ID, "beta")
	back := switchProvider(t, mgr, ag.ID, "alpha")
	if back.Labels[providerSwitchFromLabel] != "" {
		t.Fatalf("switching back should cancel the staged switch, got %v", back.Labels)
	}
	close(alpha.release)
	waitTurnFinished(t, mgr, ag.ID)
	if after, _ := mgr.Get(ag.ID); after.Persistence == nil || after.Labels[handoffPendingLabel] != "" {
		t.Fatalf("alpha should keep its session, got persistence=%+v labels=%v", after.Persistence, after.Labels)
	}
}

func TestRewindDiscardsParkedSessionsThatSawRemovedTurns(t *testing.T) {
	alpha := &recordingProvider{id: "alpha"}
	beta := &recordingProvider{id: "beta"}
	mgr, st := newRewindTestManager(t, alpha, beta)
	ag := runTurns(t, mgr, "alpha", "one", "two")
	switchProvider(t, mgr, ag.ID, "beta")
	target := userRow(t, activeRows(t, mgr, ag.ID), "two")
	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: target.Sequence, Mode: "conversation"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.TakeParkedSession(ag.ID, "alpha"); ok {
		t.Fatal("alpha's parked session remembers the removed turn and must not be resumed")
	}
}

func TestHandoffBudgetFollowsConfigAndContextWindow(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &windowProvider{recordingProvider: recordingProvider{id: "win"}, window: 8_000})
	if got := mgr.handoffBudgetTokens("win", ""); got != 2_000 {
		t.Fatalf("expected a quarter of the default model's window, got %d", got)
	}
	if got := mgr.handoffBudgetTokens("win", "big"); got != protocol.DefaultHandoffTokenBudget {
		t.Fatalf("a large window keeps the configured budget, got %d", got)
	}
	mgr.SetHandoffTokenBudget(func() int { return 1_000 })
	if got := mgr.handoffBudgetTokens("win", "large"); got != 1_000 {
		t.Fatalf("expected the configured budget, got %d", got)
	}
	if got := mgr.handoffBudgetTokens("missing", ""); got != 1_000 {
		t.Fatalf("an unknown provider keeps the configured budget, got %d", got)
	}
}

func TestHandoffRestoredAtStartupUsesConfiguredBudget(t *testing.T) {
	mgr, st := newRewindTestManager(t, &recordingProvider{id: "alpha"}, &recordingProvider{id: "beta"})
	prompts := make([]string, 10)
	for i := range prompts {
		prompts[i] = fmt.Sprintf("prompt %d %s", i, strings.Repeat("x", 2_000))
	}
	ag := runTurns(t, mgr, "alpha", prompts...)
	switchProvider(t, mgr, ag.ID, "beta")

	restarted, err := NewManager(st, mgr.getRegistry())
	if err != nil {
		t.Fatal(err)
	}
	restarted.SetHandoffTokenBudget(func() int { return protocol.MinHandoffTokenBudget })
	la, _ := restarted.lookup(ag.ID)
	la.mu.Lock()
	handoff := la.pendingHandoff
	la.mu.Unlock()
	if len(handoff) > protocol.MinHandoffTokenBudget*handoffCharsPerToken || !strings.Contains(handoff, "[Omitted ") || !strings.Contains(handoff, "prompt 9") {
		t.Fatalf("expected the restored handoff to be rebuilt within the configured budget, got %d bytes:\n%s", len(handoff), handoff)
	}
}

func TestActivityRangePagesBySequence(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
	ag := runTurns(t, mgr, "plain", "one", "two", "three")
	rows := activeRows(t, mgr, ag.ID)
	two := userRow(t, rows, "two")

	act, err := mgr.ActivityRange(ag.ID, two.Sequence, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if act.Content != fmt.Sprintf("#%d [User] two", two.Sequence) || act.NextSinceSeq != two.Sequence+1 {
		t.Fatalf("unexpected first page: %+v", act)
	}
	act, err = mgr.ActivityRange(ag.ID, act.NextSinceSeq, userRow(t, rows, "three").Sequence, 10)
	if err != nil {
		t.Fatal(err)
	}
	if act.UpdateCount != 2 || !strings.Contains(act.Content, "reply") || !strings.HasSuffix(act.Content, "[User] three") || act.NextSinceSeq != 0 {
		t.Fatalf("unexpected bounded page: %+v", act)
	}
}

func TestProviderSwitchLeavesTheOldProvidersModel(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "alpha"}, &windowProvider{recordingProvider: recordingProvider{id: "beta"}, window: 1000})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "alpha", Model: "opus", ThinkingOption: "max", Mode: "plan"}})
	if err != nil {
		t.Fatal(err)
	}
	if snap := switchProvider(t, mgr, ag.ID, "alpha"); snap.Model != "opus" || snap.ThinkingOption != "max" {
		t.Fatalf("naming the same provider changed %q, %q", snap.Model, snap.ThinkingOption)
	}
	if snap := switchProvider(t, mgr, ag.ID, "beta"); snap.Model != "" || snap.ThinkingOption != "" || snap.Mode != "plan" {
		t.Fatalf("on the new provider: model %q, thinking %q, mode %q", snap.Model, snap.ThinkingOption, snap.Mode)
	}
	snap, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Provider: "alpha", Model: "sonnet", ThinkingOption: "low"})
	if err != nil || snap.Model != "sonnet" || snap.ThinkingOption != "low" {
		t.Fatalf("a switch with a model of its own: %q, %q, %v", snap.Model, snap.ThinkingOption, err)
	}
}
