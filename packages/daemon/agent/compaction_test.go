//go:build !js

package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// overflowProvider is the demo agent with a context window that a prompt mentioning "big" always overflows, so a resent prompt overflows again.
type overflowProvider struct {
	*providers.MockProvider
	mu          sync.Mutex
	prompts     []string
	compactions int
}

func (p *overflowProvider) ID() string { return "overflow-test" }

func (p *overflowProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider = "overflow-test"
	return s
}

func (p *overflowProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	p.mu.Unlock()
	if strings.Contains(req.Prompt, "big") {
		return providers.TurnResult{}, &providers.ContextWindowExceededError{Message: "Codex ran out of room in the model's context window"}
	}
	return p.MockProvider.RunTurn(ctx, req, sink)
}

func (p *overflowProvider) Compact(ctx context.Context, req providers.CompactRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.compactions++
	p.mu.Unlock()
	return p.MockProvider.Compact(ctx, req, sink)
}

func (p *overflowProvider) received() ([]string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.prompts...), p.compactions
}

// plainProvider is the demo agent without native compaction.
type plainProvider struct {
	providers.Provider
	mu      sync.Mutex
	prompts []string
}

func (p *plainProvider) ID() string { return "plain-test" }

func (p *plainProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = "plain-test"
	return s
}

func (p *plainProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	p.mu.Unlock()
	return p.Provider.RunTurn(ctx, req, sink)
}

func newCompactionManager(t *testing.T, extra ...providers.Provider) *Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	for _, p := range extra {
		reg.Register(p)
	}
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func fastMock() *providers.MockProvider {
	m := providers.NewMockProvider()
	m.StepDelay = 15 * time.Millisecond
	return m
}

func timelineRows(t *testing.T, mgr *Manager, agentID string) []protocol.TimelineRow {
	t.Helper()
	res, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{AgentID: agentID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return res.Rows
}

func rowIndex(rows []protocol.TimelineRow, match func(protocol.TimelineItem) bool) int {
	for i, r := range rows {
		if match(r.Item) {
			return i
		}
	}
	return -1
}

func compactionRows(rows []protocol.TimelineRow) []protocol.TimelineItem {
	var out []protocol.TimelineItem
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineCompaction {
			out = append(out, r.Item)
		}
	}
	return out
}

func userTextRow(text string) func(protocol.TimelineItem) bool {
	return func(it protocol.TimelineItem) bool { return it.Type == protocol.TimelineUserMessage && it.Text == text }
}

func idleAfter(count int) func(protocol.AgentSnapshot) bool {
	return func(s protocol.AgentSnapshot) bool {
		return s.Status == protocol.AgentStatusIdle && s.CompactionCount == count && len(s.QueuedMessages) == 0
	}
}

func createAgent(t *testing.T, mgr *Manager, provider, prompt string) protocol.AgentSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateAgentRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: provider}, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func TestAutoCompactRunsBeforeTheQueuedMessage(t *testing.T) {
	mgr := newCompactionManager(t)
	mgr.SetAutoCompactDefault(func() protocol.AutoCompactConfig {
		return protocol.AutoCompactConfig{Enabled: true, ThresholdPercent: 85, Instructions: "keep the decisions"}
	})
	ag := createAgent(t, mgr, "demo", "fill context with the whole repository")
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "next step"}); err != nil {
		t.Fatal(err)
	}
	snap := waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool {
		return idleAfter(1)(s) && strings.Contains(s.LastUserText, "next step")
	})
	if snap.Usage == nil || snap.Usage.ContextWindowUsed >= 118000 {
		t.Fatalf("the context must have been compacted, usage = %+v", snap.Usage)
	}
	rows := timelineRows(t, mgr, ag.ID)
	compactions := compactionRows(rows)
	if len(compactions) != 1 {
		t.Fatalf("want one compaction row, got %+v", compactions)
	}
	c := compactions[0]
	if c.Streaming || c.Compaction == nil || c.Compaction.Trigger != protocol.CompactionAuto || c.Compaction.Instructions != "keep the decisions" || c.Compaction.BeforeTokens != 118000 || c.Compaction.AfterTokens != 11800 || c.Compaction.DurationMs <= 0 {
		t.Fatalf("compaction row = %+v %+v", c, c.Compaction)
	}
	cmp := rowIndex(rows, func(it protocol.TimelineItem) bool { return it.Type == protocol.TimelineCompaction })
	next := rowIndex(rows, userTextRow("next step"))
	if cmp < 0 || next < 0 || cmp > next {
		t.Fatalf("the compaction must run before the queued message (compaction %d, message %d)", cmp, next)
	}
}

func TestAutoCompactGate(t *testing.T) {
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	in := compactionInputs{def: protocol.AutoCompactConfig{Enabled: true, ThresholdPercent: 85}, registry: reg}
	base := func() *liveAgent {
		return &liveAgent{snap: protocol.AgentSnapshot{
			ID:          "ag-1",
			Provider:    "demo",
			Persistence: &protocol.AgentPersistenceHandle{Provider: "demo", SessionID: "demo-ag-1"},
			Usage:       &protocol.AgentUsage{ContextWindowMaxTokens: 100000, ContextWindowUsed: 90000},
		}}
	}
	cases := []struct {
		name string
		edit func(la *liveAgent)
		in   compactionInputs
		want bool
	}{
		{name: "over the threshold", edit: func(*liveAgent) {}, in: in, want: true},
		{name: "a pending permission blocks it", edit: func(la *liveAgent) {
			la.snap.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "perm-1"}}
		}, in: in},
		{name: "a pending question blocks it", edit: func(la *liveAgent) {
			la.snap.PendingQuestions = []protocol.AgentQuestionRequest{{ID: "q-1"}}
		}, in: in},
		{name: "below the threshold", edit: func(la *liveAgent) { la.snap.Usage.ContextWindowUsed = 80000 }, in: in},
		{name: "unknown context window", edit: func(la *liveAgent) { la.snap.Usage = &protocol.AgentUsage{InputTokens: 500} }, in: in},
		{name: "off by default", edit: func(*liveAgent) {}, in: compactionInputs{registry: reg}},
		{name: "the agent turned it off", edit: func(la *liveAgent) { la.snap.AutoCompact = &protocol.AutoCompactSetting{} }, in: in},
		{name: "the agent's own threshold", edit: func(la *liveAgent) {
			la.snap.AutoCompact = &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 95}
		}, in: in},
		{name: "the agent turned it on", edit: func(la *liveAgent) {
			la.snap.AutoCompact = &protocol.AutoCompactSetting{Enabled: true}
		}, in: compactionInputs{def: protocol.AutoCompactConfig{ThresholdPercent: 85}, registry: reg}, want: true},
		{name: "a provider without native compaction", edit: func(la *liveAgent) { la.snap.Provider = "gemini" }, in: in},
		{name: "no session yet", edit: func(la *liveAgent) { la.snap.Persistence = nil }, in: in},
		{name: "a compaction is already next", edit: func(la *liveAgent) {
			la.snap.QueuedMessages = []protocol.QueuedMessage{compactionQueued("ag-1", protocol.CompactionManual, "")}
		}, in: in},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			la := base()
			c.edit(la)
			if got := c.in.autoCompactLocked(la); got != c.want {
				t.Fatalf("autoCompactLocked = %v, want %v", got, c.want)
			}
		})
	}
}

func TestOverflowCompactsAndSendsThePromptAgain(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "hello")
	waitAgent(t, mgr, ag.ID, idleAfter(0))
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "overflow context with the logs"}); err != nil {
		t.Fatal(err)
	}
	// The agent is idle for a moment between the compaction and the resent prompt, so wait for the resent prompt's reply.
	snap := waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool {
		return idleAfter(1)(s) && strings.Contains(s.LastAssistantText, "overflow context with the logs")
	})
	if snap.LastError != "" {
		t.Fatalf("the retried prompt succeeded, but the agent reports %q", snap.LastError)
	}
	rows := timelineRows(t, mgr, ag.ID)
	sent := 0
	for _, r := range rows {
		if userTextRow("overflow context with the logs")(r.Item) {
			sent++
		}
		if r.Item.Type == protocol.TimelineError {
			t.Fatalf("a compacted overflow must not record an error row: %+v", r.Item)
		}
	}
	if sent != 2 {
		t.Fatalf("the overflowing prompt must be sent once more, sent %d times", sent)
	}
	compactions := compactionRows(rows)
	if len(compactions) != 1 || compactions[0].Compaction.Trigger != protocol.CompactionOverflow {
		t.Fatalf("compactions = %+v", compactions)
	}
}

func TestOverflowAfterTheRetrySurfacesTheError(t *testing.T) {
	p := &overflowProvider{MockProvider: fastMock()}
	mgr := newCompactionManager(t, p)
	ag := createAgent(t, mgr, "overflow-test", "hello")
	waitAgent(t, mgr, ag.ID, idleAfter(0))
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "a big refactor"}); err != nil {
		t.Fatal(err)
	}
	snap := waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool { return s.Status == protocol.AgentStatusError })
	if !strings.Contains(snap.LastError, "context window") || snap.CompactionCount != 1 || len(snap.QueuedMessages) != 0 {
		t.Fatalf("agent = status %s, error %q, compactions %d, queue %v", snap.Status, snap.LastError, snap.CompactionCount, snap.QueuedMessages)
	}
	prompts, compactions := p.received()
	big := 0
	for _, pr := range prompts {
		if pr == "a big refactor" {
			big++
		}
	}
	if big != 2 || compactions != 1 {
		t.Fatalf("want the prompt sent twice around one compaction, got %d prompts and %d compactions", big, compactions)
	}
	// The agent is saved with its error status before the error row is appended, so the row may land just after the status is visible.
	waitFor(t, "the second overflow to record its error", func() bool {
		return rowIndex(timelineRows(t, mgr, ag.ID), func(it protocol.TimelineItem) bool { return it.Type == protocol.TimelineError }) >= 0
	})
}

func TestGoalTurnOverflowCompactsThenTheNextGoalTurnRuns(t *testing.T) {
	p := &overflowProvider{MockProvider: fastMock()}
	mgr := newCompactionManager(t, p)
	ag := createAgent(t, mgr, "overflow-test", "hello")
	waitAgent(t, mgr, ag.ID, idleAfter(0))
	// Every goal directive repeats the objective, so every goal turn overflows: the first is compacted once, and the goal turn after the compaction surfaces the error instead of compacting again.
	if _, err := mgr.SetGoal(protocol.AgentGoalSetRequest{AgentID: ag.ID, Objective: "a big refactor", MaxTurns: 10}); err != nil {
		t.Fatal(err)
	}
	snap := waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool { return s.Status == protocol.AgentStatusError })
	if snap.CompactionCount != 1 || len(snap.QueuedMessages) != 0 {
		t.Fatalf("agent = compactions %d, queue %v", snap.CompactionCount, snap.QueuedMessages)
	}
	prompts, compactions := p.received()
	goalTurns := 0
	for _, pr := range prompts {
		if strings.HasPrefix(pr, "[Goal] Turn ") {
			goalTurns++
		}
	}
	if goalTurns != 2 || compactions != 1 || !strings.HasPrefix(prompts[len(prompts)-1], "[Goal] Turn 2 ") {
		t.Fatalf("want goal turns 1 and 2 around one compaction and no resent directive, got %q and %d compactions", prompts, compactions)
	}
}

func TestCompactWhileRunningQueuesAheadOfPrompts(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "first")
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "second"}); err != nil {
		t.Fatal(err)
	}
	resp, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID, Instructions: "focus on the tests"})
	if err != nil || resp.Unsupported {
		t.Fatalf("compact = %+v, %v", resp, err)
	}
	if _, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID}); err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get(ag.ID)
	q := snap.QueuedMessages
	if len(q) != 2 || !isCompactionSource(q[0].Source) || q[0].Text != "/compact focus on the tests" || q[1].Text != "second" {
		t.Fatalf("queue = %+v", q)
	}
	waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool { return idleAfter(1)(s) && s.LastUserText == "second" })
	rows := timelineRows(t, mgr, ag.ID)
	cmp := rowIndex(rows, func(it protocol.TimelineItem) bool { return it.Type == protocol.TimelineCompaction })
	if cmp < 0 || cmp > rowIndex(rows, userTextRow("second")) || rows[cmp].Item.Compaction.Instructions != "focus on the tests" || rows[cmp].Item.Compaction.Trigger != protocol.CompactionManual {
		t.Fatalf("the compaction must run right after the turn, before the queued prompt: %+v", rows[cmp].Item)
	}
}

func TestCompactUnsupportedOffersAHandoff(t *testing.T) {
	p := &plainProvider{Provider: fastMock()}
	mgr := newCompactionManager(t, p)
	ag := createAgent(t, mgr, "plain-test", "hello")
	waitAgent(t, mgr, ag.ID, idleAfter(0))

	resp, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID})
	if err != nil || !resp.Unsupported || len(resp.Agent.QueuedMessages) != 0 {
		t.Fatalf("a provider without native compaction must report unsupported and change nothing: %+v, %v", resp, err)
	}
	resp, err = mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID, Handoff: true})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Agent.Persistence != nil || resp.Agent.Labels[handoffPendingLabel] != "true" {
		t.Fatalf("a handoff starts a new session seeded with the history: %+v", resp.Agent)
	}
	rows := compactionRows(timelineRows(t, mgr, ag.ID))
	if len(rows) != 1 || rows[0].Compaction.Trigger != protocol.CompactionHandoff {
		t.Fatalf("compaction rows = %+v", rows)
	}
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "carry on"}); err != nil {
		t.Fatal(err)
	}
	waitAgent(t, mgr, ag.ID, func(s protocol.AgentSnapshot) bool {
		return s.Status == protocol.AgentStatusIdle && s.LastUserText == "carry on"
	})
	p.mu.Lock()
	last := p.prompts[len(p.prompts)-1]
	p.mu.Unlock()
	if !strings.Contains(last, "grew too long for the context window") || !strings.Contains(last, "hello") || !strings.HasSuffix(last, "carry on") {
		t.Fatalf("the next prompt must carry the chat history handoff, got %q", last)
	}
}

func TestCompactNeedsASession(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "")
	if _, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID}); err == nil {
		t.Fatal("an agent without a provider session has nothing to compact")
	}
	if _, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: "missing"}); err == nil {
		t.Fatal("an unknown agent must be refused")
	}
}

func TestSetAgentAutoCompact(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "")
	if _, err := mgr.SetAgentAutoCompact(protocol.AgentAutoCompactSetRequest{AgentID: ag.ID, Setting: &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 40}}); err == nil {
		t.Fatal("a threshold below 50% must be refused")
	}
	snap, err := mgr.SetAgentAutoCompact(protocol.AgentAutoCompactSetRequest{AgentID: ag.ID, Setting: &protocol.AutoCompactSetting{Enabled: true, ThresholdPercent: 70}})
	if err != nil || snap.AutoCompact == nil || snap.AutoCompact.ThresholdPercent != 70 {
		t.Fatalf("set = %+v, %v", snap.AutoCompact, err)
	}
	snap, err = mgr.SetAgentAutoCompact(protocol.AgentAutoCompactSetRequest{AgentID: ag.ID})
	if err != nil || snap.AutoCompact != nil {
		t.Fatalf("clearing the override = %+v, %v", snap.AutoCompact, err)
	}
}

func TestIsContextWindowExceeded(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&providers.ContextWindowExceededError{Message: "Codex ran out of room"}, true},
		{errors.New("prompt is too long: 213456 tokens > 200000 maximum"), true},
		{errors.New(`400 {"error":{"code":"context_length_exceeded"}}`), true},
		{errors.New("This model's maximum context length is 128000 tokens"), true},
		{errors.New("ContextOverflowError: input exceeds the model's context window"), true},
		{errors.New("Your input exceeds the context window of this model"), true},
		{&providers.UsageLimitError{Message: "You've hit your limit · resets 3pm"}, false},
		{errors.New("rate limit exceeded"), false},
		{context.Canceled, false},
		{errors.New("exit status 1"), false},
		{nil, false},
	}
	for _, c := range cases {
		if got := isContextWindowExceeded(c.err); got != c.want {
			t.Errorf("isContextWindowExceeded(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestCompactInstructionsRoundTrip(t *testing.T) {
	if compactText("") != "/compact" || compactText(" keep tests ") != "/compact keep tests" {
		t.Fatal("compactText")
	}
	if compactInstructions("/compact keep tests") != "keep tests" || compactInstructions("/compact") != "" || compactInstructions("keep tests") != "keep tests" {
		t.Fatal("compactInstructions")
	}
}

// Whoever waits for a prompt that overflowed gets the answer to that prompt, not the reply before it.
func TestWaitForFinishLastsUntilTheOverflowedPromptIsAnswered(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "hello")
	waitAgent(t, mgr, ag.ID, idleAfter(0))
	if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "overflow context with the logs"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	if err != nil || res.TimedOut || res.Canceled || !strings.Contains(res.LastMessage, "overflow context with the logs") {
		t.Fatalf("wait ended with %q (canceled %v, timed out %v), %v", res.LastMessage, res.Canceled, res.TimedOut, err)
	}
}

func TestWaitAfterCompactingAStoppedAgent(t *testing.T) {
	mgr := newCompactionManager(t)
	ag := createAgent(t, mgr, "demo", "first")
	waitAgent(t, mgr, ag.ID, idleAfter(0))
	wait := func() protocol.WaitForFinishResponse {
		t.Helper()
		res, err := mgr.WaitForFinish(t.Context(), ag.ID)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	stop := func() {
		t.Helper()
		if _, err := mgr.SendMessage(protocol.SendAgentMessageRequest{AgentID: ag.ID, Text: "hang forever"}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Abort(ag.ID); err != nil {
			t.Fatal(err)
		}
		if res := wait(); !res.Canceled {
			t.Fatalf("stopped turn = %+v", res)
		}
	}
	stop()
	if resp, err := mgr.Compact(protocol.AgentCompactRequest{AgentID: ag.ID}); err != nil || resp.Unsupported {
		t.Fatalf("compact = %+v, %v", resp, err)
	}
	res := wait()
	if res.Canceled || res.LastMessage != "" || res.Agent.CompactionCount != 1 {
		t.Fatalf("after the compaction: canceled %v, message %q, compactions %d", res.Canceled, res.LastMessage, res.Agent.CompactionCount)
	}
	// The next stopped turn is reported again.
	stop()
}
