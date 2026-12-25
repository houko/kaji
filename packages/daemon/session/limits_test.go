//go:build !js

package session

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnLimitProvider answers prompts by their words: "cost:a,b" reports those cumulative costs, "tokens" reports usage without cost, "ask" waits for a permission, and "hang" then waits until the turn is stopped. It records every prompt it receives.
type turnLimitProvider struct {
	mu      sync.Mutex
	prompts []string
}

func (p *turnLimitProvider) ID() string { return "limit-test" }
func (p *turnLimitProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "limit-test", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (p *turnLimitProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p *turnLimitProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *turnLimitProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	p.mu.Unlock()
	usage := protocol.SessionUsage{InputTokens: 100, OutputTokens: 50}
	words := strings.Fields(req.Prompt)
	for _, field := range words {
		if costs, ok := strings.CutPrefix(field, "cost:"); ok {
			for _, c := range strings.Split(costs, ",") {
				v, _ := strconv.ParseFloat(c, 64)
				usage.TotalCostUSD = v
				sink.OnUsage(usage)
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	if slices.Contains(words, "tokens") {
		sink.OnUsage(usage)
	}
	if slices.Contains(words, "ask") {
		if _, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash", Title: "Run tests"}); err != nil {
			return providers.TurnResult{}, err
		}
	}
	if slices.Contains(words, "hang") {
		<-ctx.Done()
		return providers.TurnResult{}, ctx.Err()
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done", Usage: &usage}, nil
}

// lastPrompt is the last prompt a test sent. Sessions share the provider, so a parent told that its child finished prompts it too, at a time of its own; those prompts are left out.
func (p *turnLimitProvider) lastPrompt() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, prompt := range slices.Backward(p.prompts) {
		if !strings.Contains(prompt, `kind="session-notification"`) {
			return prompt
		}
	}
	return ""
}

// newLimitTestManager counts turn time in 40ms "minutes" checked every 5ms, under the daemon limits cfg.
func newLimitTestManager(t *testing.T, prov *turnLimitProvider, cfg protocol.DaemonConfig) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, prov)
	mgr.limits.minute = 40 * time.Millisecond
	mgr.limits.slice = 5 * time.Millisecond
	mgr.limits.suspendGap = time.Hour
	mgr.limits.grace = 50 * time.Millisecond
	mgr.limits.settle = 20 * time.Millisecond
	mgr.SetLimitConfig(func() protocol.DaemonConfig { return cfg })
	return mgr
}

func createLimitSession(t *testing.T, mgr *Manager, req protocol.CreateSessionRequest) protocol.SessionSnapshot {
	t.Helper()
	req.Cwd = t.TempDir()
	req.Config.Provider = "limit-test"
	ag, err := mgr.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	return ag
}

// limitRows returns the session's limit rows: warnings (no stop ID) and stop cards.
func limitRows(t *testing.T, mgr *Manager, sessionID string) (notices, stops []protocol.TurnLimit) {
	t.Helper()
	for _, r := range activeRows(t, mgr, sessionID) {
		switch {
		case r.Item.Limit == nil:
		case r.Item.Limit.StopID == "":
			if r.Item.Type != protocol.TimelineNotification {
				t.Fatalf("warning row has type %s", r.Item.Type)
			}
			notices = append(notices, *r.Item.Limit)
		default:
			if r.Item.Type != protocol.TimelineError || r.Item.ErrorCode != protocol.ErrorCodeTurnLimit {
				t.Fatalf("stop row is %s/%s", r.Item.Type, r.Item.ErrorCode)
			}
			stops = append(stops, *r.Item.Limit)
		}
	}
	return notices, stops
}

func TestTurnTimeCounterSkipsPauseAndSleep(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	at := func(min float64) time.Time { return t0.Add(time.Duration(min * float64(time.Minute))) }
	// The limit counter is the stall counter never re-armed by progress: it adds up every counted slice.
	c := newStallCounter(3*time.Minute, time.Minute, 30*time.Second, t0)
	if c.tick(at(1), false) {
		t.Fatal("expired after one minute")
	}
	// Ten minutes waiting for a permission answer do not count.
	for m := 2.0; m <= 11; m++ {
		if c.tick(at(m), true) {
			t.Fatal("expired while paused")
		}
	}
	// The laptop slept for eight hours.
	if c.tick(at(11+8*60), false) {
		t.Fatal("a slept slice counted")
	}
	if c.tick(at(12+8*60), false) || c.idle != 2*time.Minute {
		t.Fatalf("used %v after two counted minutes", c.idle)
	}
	if !c.tick(at(13+8*60), false) {
		t.Fatal("did not expire after three counted minutes")
	}
}

func TestTurnTimeLimitWarnsOnceAndStops(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{TurnMaxMinutes: 2})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	waitTurnFinished(t, mgr, ag.ID)

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusError || snap.LastError != "Turn time limit reached (2 min) — turn stopped" {
		t.Fatalf("status = %s, lastError = %q", snap.Status, snap.LastError)
	}
	if snap.Limits == nil || snap.Limits.Stop == nil || snap.Limits.Stop.Kind != protocol.LimitTurnTime || snap.Limits.Stop.Holds() {
		t.Fatalf("stop = %+v", snap.Limits)
	}
	notices, stops := limitRows(t, mgr, ag.ID)
	if len(notices) != 1 || notices[0].Kind != protocol.LimitTurnTime || !strings.HasPrefix(notices[0].Text(), "Turn time limit: ") {
		t.Fatalf("notices = %+v", notices)
	}
	if len(stops) != 1 || stops[0].StopID != snap.Limits.Stop.StopID || stops[0].Limit != 2 {
		t.Fatalf("stops = %+v, want the session's stop", stops)
	}

	// The next turn clears the stop.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello"})
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Limits.Stop != nil {
		t.Fatalf("after the next turn: status = %s, stop = %+v", snap.Status, snap.Limits.Stop)
	}
}

func TestTurnTimeLimitExcludesPermissionWait(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{TurnMaxMinutes: 1})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask"})
	perm := waitPendingPermission(t, mgr, ag.ID)
	// Ten "minutes" of waiting for the user.
	requireStillRunning(t, mgr, ag.ID)
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: perm.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle {
		t.Fatalf("status = %s (%s), want idle", snap.Status, snap.LastError)
	}
}

func TestTurnCostLimitStopsTurn(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{TurnMaxCostUSD: 1})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	// The provider's counter is cumulative: 0.5, 0.85 and 1.2 USD into the turn.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:0.5,0.85,1.2 hang"})
	waitTurnFinished(t, mgr, ag.ID)

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusError || snap.LastError != "Turn cost limit reached ($1.00) — turn stopped" {
		t.Fatalf("status = %s, lastError = %q", snap.Status, snap.LastError)
	}
	if math.Abs(snap.Limits.CostUsedUSD-1.2) > 1e-9 {
		t.Fatalf("lifetime cost = %v, want 1.2", snap.Limits.CostUsedUSD)
	}
	notices, stops := limitRows(t, mgr, ag.ID)
	if len(notices) != 1 || notices[0].Kind != protocol.LimitTurnCost || notices[0].Text() != "Turn cost limit: $0.15 of $1.00 left" {
		t.Fatalf("notices = %+v", notices)
	}
	if len(stops) != 1 || stops[0].Kind != protocol.LimitTurnCost {
		t.Fatalf("stops = %+v", stops)
	}

	// The next turn's cost is the counter's growth: 1.6 - 1.2.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1.6"})
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.Limits.CostUsedUSD < 1.59 || snap.Limits.CostUsedUSD > 1.61 {
		t.Fatalf("second turn: status = %s, lifetime cost = %v", snap.Status, snap.Limits.CostUsedUSD)
	}
}

// Claude reports a turn's cost only in its final result: a turn whose last report crosses its cost limit has ended already, so it settles as finished with a warning rather than as stopped.
func TestTurnCostLimitCrossedAtTurnEndWarns(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{TurnMaxCostUSD: 1})
	mgr.limits.settle = time.Minute
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1.5"})
	waitTurnFinished(t, mgr, ag.ID)

	deadline := time.Now().Add(5 * time.Second)
	var notices, stops []protocol.TurnLimit
	for time.Now().Before(deadline) {
		if notices, stops = limitRows(t, mgr, ag.ID); len(notices) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.LastError != "" || (snap.Limits.Stop != nil) {
		t.Fatalf("status = %s, lastError = %q, stop = %+v", snap.Status, snap.LastError, snap.Limits.Stop)
	}
	if len(stops) != 0 || len(notices) != 1 || notices[0].Kind != protocol.LimitTurnCost {
		t.Fatalf("notices = %+v, stops = %+v", notices, stops)
	}
	if math.Abs(snap.Limits.CostUsedUSD-1.5) > 1e-9 {
		t.Fatalf("lifetime cost = %v, want 1.5", snap.Limits.CostUsedUSD)
	}
}

func TestCostLimitsSkipProviderWithoutCost(t *testing.T) {
	mgr := newLimitTestManager(t, &turnLimitProvider{}, protocol.DaemonConfig{TurnMaxCostUSD: 0.01, SessionMaxCostUSD: 0.01})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	for range 3 {
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "tokens"})
		waitTurnFinished(t, mgr, ag.ID)
	}
	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || snap.Limits != nil || len(snap.QueuedMessages) != 0 {
		t.Fatalf("status = %s, limits = %+v, queued = %d", snap.Status, snap.Limits, len(snap.QueuedMessages))
	}
}

func TestCostCapHoldsNextTurnAndKeepsQueue(t *testing.T) {
	prov := &turnLimitProvider{}
	mgr := newLimitTestManager(t, prov, protocol.DaemonConfig{SessionMaxCostUSD: 1})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "cost:1.5"})
	waitTurnFinished(t, mgr, ag.ID)

	snap, _ := mgr.Get(ag.ID)
	stop := snap.Limits.Stop
	if snap.Status != protocol.SessionStatusIdle || stop == nil || stop.Kind != protocol.LimitCostCap || stop.Text() != "Cost cap reached: $1.00" {
		t.Fatalf("status = %s, stop = %+v", snap.Status, stop)
	}
	if !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionBudget {
		t.Fatalf("attention = %v/%q", snap.AttentionRequired, snap.AttentionReason)
	}

	// New messages wait in the queue, and the card is not repeated.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "first after cap"})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "second after cap"})
	snap, _ = mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusIdle || len(snap.QueuedMessages) != 2 || prov.lastPrompt() != "cost:1.5" {
		t.Fatalf("status = %s, queued = %d, last prompt %q", snap.Status, len(snap.QueuedMessages), prov.lastPrompt())
	}
	if _, stops := limitRows(t, mgr, ag.ID); len(stops) != 1 {
		t.Fatalf("got %d stop cards, want 1", len(stops))
	}

	// "Send now" on a held queue keeps the message in its place.
	if _, err := mgr.PromoteQueuedMessageNow(ag.ID, snap.QueuedMessages[1].ID); err == nil {
		t.Fatal("sent a queued message past the cost cap")
	}
	if snap, _ = mgr.Get(ag.ID); len(snap.QueuedMessages) != 2 || snap.QueuedMessages[0].Text != "first after cap" || prov.lastPrompt() != "cost:1.5" {
		t.Fatalf("after send now: queued = %+v, last prompt %q", snap.QueuedMessages, prov.lastPrompt())
	}

	// A stale card cannot act.
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, StopID: "lim-stale", ContinueOnce: true}, ""); err == nil {
		t.Fatal("continued past a stale stop")
	}

	// "Continue once" runs the first queued message past the cap; the cap holds again after it.
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, StopID: stop.StopID, ContinueOnce: true}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	snap, _ = mgr.Get(ag.ID)
	if prov.lastPrompt() != "first after cap" || len(snap.QueuedMessages) != 1 || !snap.Limits.Stop.Holds() || snap.Limits.Stop.StopID == stop.StopID {
		t.Fatalf("after continue once: last prompt %q, queued = %d, stop = %+v", prov.lastPrompt(), len(snap.QueuedMessages), snap.Limits.Stop)
	}

	// Raising the cap lets the rest of the queue run.
	five := 5.0
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, MaxCostUSD: &five}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	waitTurnFinished(t, mgr, ag.ID)
	snap, _ = mgr.Get(ag.ID)
	if prov.lastPrompt() != "second after cap" || len(snap.QueuedMessages) != 0 || snap.Limits.Stop != nil || snap.AttentionReason == protocol.AttentionBudget {
		t.Fatalf("after raising: last prompt %q, queued = %d, stop = %+v, attention %q", prov.lastPrompt(), len(snap.QueuedMessages), snap.Limits.Stop, snap.AttentionReason)
	}
}

func TestRaisingTurnLimitContinuesStoppedTurn(t *testing.T) {
	prov := &turnLimitProvider{}
	mgr := newLimitTestManager(t, prov, protocol.DaemonConfig{TurnMaxMinutes: 1})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	waitTurnFinished(t, mgr, ag.ID)
	snap, _ := mgr.Get(ag.ID)
	stop := snap.Limits.Stop

	// A limit that is not higher leaves the card in place.
	one := 1
	if snap, _ = mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, TurnMaxMinutes: &one, StopID: stop.StopID}, ""); snap.Limits.Stop == nil {
		t.Fatal("an unchanged limit cleared the stop")
	}
	thirty := 30
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: ag.ID, TurnMaxMinutes: &thirty, StopID: stop.StopID}, ""); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	snap, _ = mgr.Get(ag.ID)
	if prov.lastPrompt() != limitContinuePrompt || snap.Status != protocol.SessionStatusIdle || snap.Limits.TurnMinutes(protocol.DaemonConfig{}) != 30 {
		t.Fatalf("last prompt %q, status %s, limits %+v", prov.lastPrompt(), snap.Status, snap.Limits)
	}
}

func TestChildBudgetWarnsHoldsAndNotifiesParent(t *testing.T) {
	prov := &turnLimitProvider{}
	mgr := newLimitTestManager(t, prov, protocol.DaemonConfig{ChildSessionDefaultBudget: protocol.ChildBudget{Turns: 3}})
	lead := createLimitSession(t, mgr, protocol.CreateSessionRequest{})
	if lead.Limits != nil {
		t.Fatalf("a root session got limits %+v", lead.Limits)
	}

	// Without a budget of its own, a subagent gets the daemon's default.
	def := createLimitSession(t, mgr, protocol.CreateSessionRequest{CallerSessionID: lead.ID})
	if def.Limits == nil || def.Limits.Budget == nil || def.Limits.Budget.Turns != 3 {
		t.Fatalf("default child budget = %+v", def.Limits)
	}

	child := createLimitSession(t, mgr, protocol.CreateSessionRequest{CallerSessionID: lead.ID, NotifyOnFinish: true, Prompt: "start", Budget: &protocol.ChildBudget{Turns: 5}})
	if child.ParentSessionID != lead.ID {
		t.Fatalf("parent = %q", child.ParentSessionID)
	}
	for i := 2; i <= 4; i++ {
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "step " + strconv.Itoa(i)})
		waitTurnFinished(t, mgr, child.ID)
		if strings.Contains(prov.lastPrompt(), "Budget:") {
			t.Fatalf("turn %d was warned early: %q", i, prov.lastPrompt())
		}
	}
	// The fifth turn starts with 80% used and is told so.
	mgr.SubscribeFinish(lead.ID, child.ID)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "step 5"})
	waitTurnFinished(t, mgr, child.ID)
	if want := "step 5\n\n[Kaji] Budget: 1 turn (including this one) left; finish your task and report your results."; prov.lastPrompt() != want {
		t.Fatalf("fifth prompt = %q", prov.lastPrompt())
	}
	snap, _ := mgr.Get(child.ID)
	if snap.Status != protocol.SessionStatusIdle || !snap.Limits.Stop.Holds() || snap.Limits.Stop.Kind != protocol.LimitBudget || snap.AttentionReason != protocol.AttentionBudget {
		t.Fatalf("child after budget: status %s, stop %+v, attention %q", snap.Status, snap.Limits.Stop, snap.AttentionReason)
	}
	if b := snap.Limits.Budget; b.TurnsUsed != 5 || b.TokensUsed != 5*150 {
		t.Fatalf("budget used = %+v", b)
	}

	// The lead hears that the child stopped for its budget.
	deadline := time.Now().Add(5 * time.Second)
	for !leadHeard(t, mgr, lead.ID, "stopped: it used up its budget") {
		if time.Now().After(deadline) {
			t.Fatal("the lead was not told the child used up its budget")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The child cannot raise its own budget or its lead's; the lead can raise the child's, and the queued message runs.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: child.ID, Text: "after budget"})
	more := &protocol.ChildBudget{Turns: 10}
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: child.ID, Budget: more}, child.ID); err == nil {
		t.Fatal("the child raised its own budget")
	}
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: lead.ID, Budget: more}, child.ID); err == nil {
		t.Fatal("the child changed its lead's limits")
	}
	if _, err := mgr.SetLimits(protocol.SessionLimitsSetRequest{SessionID: child.ID, Budget: more}, lead.ID); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, child.ID)
	if snap, _ = mgr.Get(child.ID); prov.lastPrompt() != "after budget" || snap.Limits.Stop != nil || snap.Limits.Budget.TurnsUsed != 6 {
		t.Fatalf("after raising: last prompt %q, limits %+v", prov.lastPrompt(), snap.Limits)
	}
}

// leadHeard reports whether a session message containing text reached the lead's timeline.
func leadHeard(t *testing.T, mgr *Manager, leadID, text string) bool {
	t.Helper()
	for _, r := range activeRows(t, mgr, leadID) {
		if r.Item.Detail != nil && strings.Contains(r.Item.Detail.Output, text) {
			return true
		}
	}
	return false
}

func TestBudgetNote(t *testing.T) {
	cases := []struct {
		b    protocol.ChildBudget
		want string
	}{
		{protocol.ChildBudget{Turns: 10, TurnsUsed: 7}, ""},
		{protocol.ChildBudget{Turns: 10, TurnsUsed: 8}, "[Kaji] Budget: 2 turns (including this one) left; finish your task and report your results."},
		{protocol.ChildBudget{Tokens: 1000, TokensUsed: 900, CostUSD: 5, CostUsedUSD: 4.5}, "[Kaji] Budget: 100 tokens, $0.50 left; finish your task and report your results."},
	}
	for _, tc := range cases {
		if got := budgetNote(tc.b); got != tc.want {
			t.Errorf("budgetNote(%+v) = %q, want %q", tc.b, got, tc.want)
		}
	}
}
