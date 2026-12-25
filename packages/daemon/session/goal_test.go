//go:build !js

package session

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

func TestParseGoalVerdict(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		ok     bool
		status string
		reason string
	}{
		{name: "fenced json", text: "Done.\n```json\n{\"goal_status\":\"complete\",\"reason\":\"tests pass\"}\n```", ok: true, status: "complete", reason: "tests pass"},
		{name: "last valid block wins", text: "```json\n{\"goal_status\":\"continue\",\"reason\":\"a\"}\n```\nlater\n```json\n{\"goal_status\":\"blocked\",\"reason\":\"b\"}\n```", ok: true, status: "blocked", reason: "b"},
		{name: "invalid later block keeps the earlier one", text: "```json\n{\"goal_status\":\"continue\",\"reason\":\"a\"}\n```\n```json\n{\"goal_status\":\"done\"}\n```", ok: true, status: "continue", reason: "a"},
		{name: "fence without language", text: "```\n{\"goal_status\":\"continue\"}\n```", ok: true, status: "continue"},
		{name: "other code blocks are skipped", text: "```go\nfunc main() {}\n```\n```json\n{\"goal_status\":\"complete\",\"reason\":\"ok\"}\n```", ok: true, status: "complete", reason: "ok"},
		{name: "bare object fallback", text: "Verdict: {\"goal_status\": \"continue\", \"reason\": \" more to do \"}", ok: true, status: "continue", reason: "more to do"},
		{name: "template echo is not a verdict", text: "```json\n{\"goal_status\":\"complete|continue|blocked\",\"reason\":\"<one short sentence>\"}\n```"},
		{name: "prose is never inferred", text: "The goal is complete and all tests pass."},
		{name: "broken json", text: "```json\n{\"goal_status\":\"complete\",\n```"},
		{name: "empty", text: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, ok := parseGoalVerdict(c.text)
			if ok != c.ok || v.status != c.status || v.reason != c.reason {
				t.Fatalf("parseGoalVerdict = %+v, %v; want %q %q, %v", v, ok, c.status, c.reason, c.ok)
			}
		})
	}
}

func TestDecideGoalGuardRails(t *testing.T) {
	base := protocol.SessionGoal{Objective: "ship", Status: protocol.GoalActive, Turns: 2, RunID: "turn-1"}
	verdict := func(status, reason string) *goalVerdict { return &goalVerdict{status: status, reason: reason} }
	reset := time.Now().Add(time.Hour)
	cases := []struct {
		name   string
		goal   func(g *protocol.SessionGoal)
		o      goalOutcome
		status string
		fire   bool
		check  func(t *testing.T, g protocol.SessionGoal)
	}{
		{name: "continue fires the next turn", o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("continue", "half way")}, status: protocol.GoalActive, fire: true, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.LastReason != "half way" || g.NoProgressStreak != 0 || g.RunID != "" {
				t.Fatalf("goal = %+v", g)
			}
		}},
		{name: "queued input runs first", o: goalOutcome{goalTurn: true, toolUse: true, continues: true, verdict: verdict("continue", "")}, status: protocol.GoalActive},
		{name: "complete with a check", o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("complete", "tests pass")}, status: protocol.GoalComplete},
		{name: "complete without a check is not accepted", o: goalOutcome{goalTurn: true, verdict: verdict("complete", "trust me")}, status: protocol.GoalActive, fire: true, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.NoProgressStreak != 1 || !strings.Contains(g.LastReason, "no check ran") {
				t.Fatalf("goal = %+v", g)
			}
		}},
		{name: "blocked stops with the reason", o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("blocked", "need a token")}, status: protocol.GoalBlocked, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.LastReason != "need a token" {
				t.Fatalf("reason = %q", g.LastReason)
			}
		}},
		{name: "missing verdict counts as no progress", o: goalOutcome{goalTurn: true, toolUse: true}, status: protocol.GoalActive, fire: true, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.NoProgressStreak != 1 {
				t.Fatalf("streak = %d", g.NoProgressStreak)
			}
		}},
		{name: "no progress limit pauses", goal: func(g *protocol.SessionGoal) { g.NoProgressLimit, g.NoProgressStreak = 2, 1 }, o: goalOutcome{goalTurn: true, verdict: verdict("continue", "")}, status: protocol.GoalPaused},
		{name: "turn limit", goal: func(g *protocol.SessionGoal) { g.MaxTurns = 2 }, o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("continue", "")}, status: protocol.GoalBudgetLimited},
		{name: "token budget", goal: func(g *protocol.SessionGoal) { g.BudgetTokens, g.TokensUsed = 1000, 600 }, o: goalOutcome{goalTurn: true, toolUse: true, tokens: 500, verdict: verdict("continue", "")}, status: protocol.GoalBudgetLimited, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.TokensUsed != 1100 {
				t.Fatalf("tokens = %d", g.TokensUsed)
			}
		}},
		{name: "a user turn does not count", goal: func(g *protocol.SessionGoal) { g.RunID = "" }, o: goalOutcome{tokens: 900, verdict: verdict("complete", "")}, status: protocol.GoalActive, fire: true, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.Turns != 2 || g.TokensUsed != 0 {
				t.Fatalf("goal = %+v", g)
			}
		}},
		{name: "a user turn after a usage limit continues the goal", goal: func(g *protocol.SessionGoal) { g.Status, g.ResetAt = protocol.GoalUsageLimited, &reset }, o: goalOutcome{}, status: protocol.GoalActive, fire: true, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.ResetAt != nil {
				t.Fatal("the reset time must clear")
			}
		}},
		{name: "pause during the turn wins over continue", goal: func(g *protocol.SessionGoal) { g.Status = protocol.GoalPaused }, o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("continue", "")}, status: protocol.GoalPaused},
		{name: "pause during the turn keeps a completion", goal: func(g *protocol.SessionGoal) { g.Status = protocol.GoalPaused }, o: goalOutcome{goalTurn: true, toolUse: true, verdict: verdict("complete", "")}, status: protocol.GoalComplete},
		{name: "stop pauses", o: goalOutcome{goalTurn: true, canceled: true}, status: protocol.GoalPaused},
		{name: "interrupt by queued input keeps the goal", o: goalOutcome{goalTurn: true, canceled: true, continues: true}, status: protocol.GoalActive},
		{name: "usage limit waits for the reset", o: goalOutcome{goalTurn: true, err: errors.New("limit"), limited: &protocol.SessionUsageLimit{ResetAt: &reset}}, status: protocol.GoalUsageLimited, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.ResetAt == nil || !g.ResetAt.Equal(reset) {
				t.Fatalf("reset = %v", g.ResetAt)
			}
		}},
		{name: "a failure blocks", o: goalOutcome{goalTurn: true, err: errors.New("provider crashed")}, status: protocol.GoalBlocked, check: func(t *testing.T, g protocol.SessionGoal) {
			if g.LastReason != "provider crashed" {
				t.Fatalf("reason = %q", g.LastReason)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := base
			if c.goal != nil {
				c.goal(&g)
			}
			next, fire := decideGoal(g, c.o)
			if next.Status != c.status || fire != c.fire {
				t.Fatalf("decideGoal = %q fire=%v; want %q fire=%v (%+v)", next.Status, fire, c.status, c.fire, next)
			}
			if c.check != nil {
				c.check(t, next)
			}
		})
	}
}

func TestGoalDirective(t *testing.T) {
	g := protocol.SessionGoal{Objective: "Make the parser tests pass", MaxTurns: 5, LastReason: "fixed the lexer"}
	first := goalDirective(g, 1)
	if !strings.HasPrefix(first, "[Goal] Turn 1 of at most 5. Work autonomously") || strings.Contains(first, "Last status note") {
		t.Fatalf("first directive = %q", first)
	}
	next := goalDirective(g, 2)
	for _, want := range []string{"[Goal] Turn 2 of at most 5. Continue", "Make the parser tests pass", "Last status note: fixed the lexer", "\"goal_status\":\"complete|continue|blocked\""} {
		if !strings.Contains(next, want) {
			t.Fatalf("directive lacks %q: %q", want, next)
		}
	}
	if _, ok := parseGoalVerdict(next); ok {
		t.Fatal("the directive's own template must not parse as a verdict")
	}
}

// goalProvider answers goal turns with scripted verdicts and records every prompt. A turn waits for release when gated.
type goalProvider struct {
	providers.Provider
	mu       sync.Mutex
	prompts  []string
	verdicts []string
	noTools  bool
	tokens   int
	gate     chan struct{}
}

func (*goalProvider) ID() string { return "goal-test" }

func (p *goalProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = "goal-test"
	return s
}

func (p *goalProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	gate, noTools, tokens := p.gate, p.noTools, p.tokens
	verdict := ""
	if strings.HasPrefix(req.Prompt, "[Goal]") {
		verdict = "continue"
		if len(p.verdicts) > 0 {
			verdict, p.verdicts = p.verdicts[0], p.verdicts[1:]
		}
	}
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		}
	}
	if !noTools {
		sink.OnToolCallStart("call-1", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./..."})
		sink.OnToolCallUpdate("call-1", protocol.ToolCallCompleted, nil)
	}
	reply := "ok"
	if verdict != "" {
		reply = "Worked on it.\n```json\n{\"goal_status\":\"" + verdict + "\",\"reason\":\"" + verdict + " reason\"}\n```"
	}
	sink.OnAssistantDelta(reply)
	return providers.TurnResult{LastText: reply, Usage: &protocol.SessionUsage{InputTokens: tokens}}, nil
}

func (p *goalProvider) received() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.prompts...)
}

func (p *goalProvider) release() { p.gate <- struct{}{} }

func newGoalManager(t *testing.T, p *goalProvider) (*Manager, *store.Store, protocol.SessionSnapshot) {
	t.Helper()
	st, _ := store.Open(":memory:")
	t.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(p)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "goal-test"}})
	if err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle })
	return mgr, st, ag
}

func goalPrompts(prompts []string) int {
	n := 0
	for _, p := range prompts {
		if strings.HasPrefix(p, "[Goal]") {
			n++
		}
	}
	return n
}

func settled(status string) func(protocol.SessionSnapshot) bool {
	return func(s protocol.SessionSnapshot) bool {
		return s.Status != protocol.SessionStatusRunning && s.Goal != nil && s.Goal.Status == status
	}
}

func TestGoalRunsUntilVerifiedComplete(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"continue", "continue", "complete"}, tokens: 100}
	mgr, st, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "  "}); err == nil {
		t.Fatal("an empty objective must be refused")
	}
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Make the parser tests pass"}); err != nil {
		t.Fatal(err)
	}
	done := waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle && s.Goal == nil })
	got := p.received()
	if len(got) != 3 || !strings.HasPrefix(got[0], "[Goal] Turn 1.") || !strings.HasPrefix(got[2], "[Goal] Turn 3.") || !strings.Contains(got[1], "Last status note: continue reason") {
		t.Fatalf("prompts = %q", got)
	}
	// The divider is appended right after the final turn settles.
	var rows []protocol.TimelineRow
	waitSession(t, mgr, done.ID, func(protocol.SessionSnapshot) bool {
		rows, _, _ = st.FetchTimelineTail(done.ID, 100, false)
		return len(rows) > 0 && rows[len(rows)-1].Item.Type == protocol.TimelineGoalAchieved
	})
	var goalTurns, users int
	var achieved *protocol.TimelineGoal
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineGoalTurn:
			goalTurns++
			if r.Item.Goal == nil || r.Item.Goal.Turn != goalTurns {
				t.Fatalf("goal turn row %d = %+v", goalTurns, r.Item.Goal)
			}
		case protocol.TimelineUserMessage:
			users++
		case protocol.TimelineGoalAchieved:
			achieved = r.Item.Goal
		}
	}
	if goalTurns != 3 || users != 0 {
		t.Fatalf("timeline has %d goal turns and %d user messages, want 3 and 0", goalTurns, users)
	}
	if achieved == nil || achieved.Turns != 3 || achieved.TokensUsed != 300 || achieved.Objective != "Make the parser tests pass" {
		t.Fatalf("achieved divider = %+v", achieved)
	}
}

func TestGoalTurnLimitAndResume(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider()}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Refactor", MaxTurns: 2}); err != nil {
		t.Fatal(err)
	}
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalBudgetLimited))
	if snap.Goal.Turns != 2 || goalPrompts(p.received()) != 2 {
		t.Fatalf("goal = %+v, prompts = %d", snap.Goal, goalPrompts(p.received()))
	}
	resume := false
	if _, err := mgr.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, Paused: &resume}); err == nil {
		t.Fatal("resuming with the turn limit used up must be refused")
	}
	limit := 3
	if _, err := mgr.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, MaxTurns: &limit, Paused: &resume}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool {
		return settled(protocol.GoalBudgetLimited)(s) && s.Goal.Turns == 3
	})
	if goalPrompts(p.received()) != 3 {
		t.Fatalf("prompts = %d, want 3", goalPrompts(p.received()))
	}
}

func TestGoalTokenBudget(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), tokens: 600}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Refactor", BudgetTokens: 1000}); err != nil {
		t.Fatal(err)
	}
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalBudgetLimited))
	if snap.Goal.Turns != 2 || snap.Goal.TokensUsed != 1200 {
		t.Fatalf("goal = %+v", snap.Goal)
	}
}

func TestGoalNoProgressPauses(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), noTools: true}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Refactor", NoProgressLimit: 2}); err != nil {
		t.Fatal(err)
	}
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalPaused))
	if snap.Goal.Turns != 2 || snap.Goal.NoProgressStreak != 2 {
		t.Fatalf("goal = %+v", snap.Goal)
	}
}

func TestGoalBlockedVerdictAndClear(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"blocked"}}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Rotate the key"}); err != nil {
		t.Fatal(err)
	}
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalBlocked))
	if snap.Goal.LastReason != "blocked reason" || snap.Goal.Turns != 1 {
		t.Fatalf("goal = %+v", snap.Goal)
	}
	cleared, err := mgr.ClearGoal(ag.ID)
	if err != nil || cleared.Goal != nil {
		t.Fatalf("clear = %+v, %v", cleared.Goal, err)
	}
	if _, err := mgr.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID}); err == nil {
		t.Fatal("updating a cleared goal must fail")
	}
}

func TestGoalUserMessageRunsFirstAndDoesNotCount(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), verdicts: []string{"continue", "complete"}, gate: make(chan struct{})}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Ship the release"}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusRunning })
	if _, err := mgr.sendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "How is it going?"}, nil); err != nil {
		t.Fatal(err)
	}
	p.release() // goal turn 1
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return len(p.received()) == 2 })
	if snap, _ := mgr.Get(ag.ID); snap.Goal.Turns != 1 || snap.Goal.RunID != "" {
		t.Fatalf("the user's turn must not count as a goal turn: %+v", snap.Goal)
	}
	p.release() // the user's message
	p.release() // goal turn 2
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusIdle && s.Goal == nil })
	got := p.received()
	if len(got) != 3 || got[1] != "How is it going?" || !strings.HasPrefix(got[2], "[Goal] Turn 2.") {
		t.Fatalf("prompts = %q", got)
	}
}

func TestGoalPauseAndStopWin(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), gate: make(chan struct{})}
	mgr, _, ag := newGoalManager(t, p)
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Ship the release"}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusRunning })
	pause := true
	if _, err := mgr.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, Paused: &pause}); err != nil {
		t.Fatal(err)
	}
	p.release()
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalPaused))
	time.Sleep(50 * time.Millisecond)
	if n := len(p.received()); n != 1 || snap.Goal.Turns != 1 {
		t.Fatalf("a paused goal must not continue: %d prompts, %+v", n, snap.Goal)
	}

	resume := false
	if _, err := mgr.UpdateGoal(protocol.SessionGoalUpdateRequest{SessionID: ag.ID, Paused: &resume}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusRunning && s.Goal.Turns == 2
	})
	if err := mgr.Abort(ag.ID); err != nil {
		t.Fatal(err)
	}
	snap = waitSession(t, mgr, ag.ID, settled(protocol.GoalPaused))
	if snap.Goal.Turns != 2 || len(p.received()) != 2 {
		t.Fatalf("stopping a goal turn must pause the goal: %+v", snap.Goal)
	}
}

func TestGoalPausesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-goal", WorkspaceID: "ws-1", Cwd: dir, Provider: "goal-test", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", Goal: &protocol.SessionGoal{Objective: "Ship", Status: protocol.GoalActive, Turns: 1, RunID: "turn-1"}})
	if err != nil {
		t.Fatal(err)
	}
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(&goalProvider{Provider: providers.NewMockProvider()})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	got, _ := mgr.Get(snap.ID)
	if got.Goal == nil || got.Goal.Status != protocol.GoalPaused || got.Goal.RunID != "" || got.Goal.Turns != 1 {
		t.Fatalf("goal after restart = %+v", got.Goal)
	}
}

func TestStaleGoalTurnIsDropped(t *testing.T) {
	p := &goalProvider{Provider: providers.NewMockProvider(), gate: make(chan struct{})}
	mgr, _, ag := newGoalManager(t, p)
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindGoal, SessionID: ag.ID}
	// A goal turn sent after the goal was cleared, as continueGoal can race with a clear, does not run.
	if _, err := mgr.sendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "[Goal] Turn 1"}, src); err != nil {
		t.Fatal(err)
	}
	if snap, _ := mgr.Get(ag.ID); snap.Status == protocol.SessionStatusRunning || len(p.received()) != 0 {
		t.Fatalf("a goal turn without an active goal must not run: %s, %d prompts", snap.Status, len(p.received()))
	}

	// A goal turn sent while the user's turn runs is not queued behind it; the goal continues when that turn ends.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "user work"}); err != nil {
		t.Fatal(err)
	}
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool { return s.Status == protocol.SessionStatusRunning })
	if _, err := mgr.SetGoal(protocol.SessionGoalSetRequest{SessionID: ag.ID, Objective: "Ship the release", MaxTurns: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.sendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "[Goal] Turn 1"}, src); err != nil {
		t.Fatal(err)
	}
	if snap, _ := mgr.Get(ag.ID); len(snap.QueuedMessages) != 0 {
		t.Fatalf("a goal turn must not queue behind other work: %+v", snap.QueuedMessages)
	}
	p.release()
	waitSession(t, mgr, ag.ID, func(s protocol.SessionSnapshot) bool {
		return s.Status == protocol.SessionStatusRunning && s.Goal != nil && s.Goal.Turns == 1
	})
	p.release()
	snap := waitSession(t, mgr, ag.ID, settled(protocol.GoalBudgetLimited))
	if got := goalPrompts(p.received()); got != 1 || snap.Goal.Turns != 1 {
		t.Fatalf("exactly one goal turn should run: %d prompts, %+v", got, snap.Goal)
	}
}
