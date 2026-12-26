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

// budgetManager has a provider that reports what its prompts say, and settings that the test can change.
func budgetManager(t *testing.T, cfg protocol.DaemonConfig) (*Manager, *store.Store, func(protocol.DaemonConfig)) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(&turnLimitProvider{})
	m, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	m.SetLimitConfig(func() protocol.DaemonConfig { mu.Lock(); defer mu.Unlock(); return cfg })
	return m, st, func(c protocol.DaemonConfig) { mu.Lock(); cfg = c; mu.Unlock() }
}

func budgetSession(t *testing.T, m *Manager, caller, title string) protocol.SessionSnapshot {
	t.Helper()
	snap, err := m.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), CallerSessionID: caller, Config: protocol.SessionConfig{Provider: "limit-test", Title: title}})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// heardOfSwarm returns the messages about workers in a lead's conversation.
func heardOfSwarm(t *testing.T, st *store.Store, leadID string) (out []string) {
	t.Helper()
	rows, _, err := st.FetchTimelineTail(leadID, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if strings.HasPrefix(r.Item.ToolName, "session_") {
			out = append(out, r.Item.Detail.Output)
		}
	}
	return out
}

func TestSwarmEndsWhenItsMoneyIsSpent(t *testing.T) {
	m, st, set := budgetManager(t, protocol.DaemonConfig{SwarmMaxCostUSD: 100})
	m.SetSwarmBudgetClock(5*time.Millisecond, time.Minute)
	lead := budgetSession(t, m, "", "Lead")
	a, b := budgetSession(t, m, lead.ID, "a"), budgetSession(t, m, lead.ID, "b")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID}, []store.SwarmTask{{Title: "a", Prompt: "p"}, {Title: "b", Prompt: "p"}, {Title: "c", Prompt: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	for i, w := range []string{a.ID, b.ID} {
		m.PlaceSwarmTask(queued[i].ID, SwarmWorker{Branch: "kaji/" + queued[i].Queued.Title})
		m.editSwarmTask(queued[i].ID, func(s *store.FinishSubscription) bool { s.ChildSessionID = w; return true })
		m.SwarmTaskStarted(queued[i].ID)
	}
	// The cost of a turn that is over and that of one still running both count, over all workers.
	deliver(t, m, a.ID, "cost:3")
	waitFor(t, "a to end", func() bool { return m.taskNow(queued[0].ID).Done })
	deliver(t, m, b.ID, "cost:1,2.5 hang")
	waitFor(t, "the cost", func() bool { return m.SwarmBudget(sw.ID).CostUSD == 5.5 })
	time.Sleep(30 * time.Millisecond)
	if s := m.SwarmStatus(); len(s) != 1 || s[0].Budget.Stop != nil || s[0].Budget.MaxCostUSD != 100 || s[0].Budget.MaxMinutes != protocol.DefaultSwarmMaxMinutes {
		t.Fatalf("stopped below its limit: %+v", s)
	}

	// The user's setting counts for a swarm at work.
	set(protocol.DaemonConfig{SwarmMaxCostUSD: 5})
	waitFor(t, "the message", func() bool { return len(heardOfSwarm(t, st, lead.ID)) > 0 })
	heard := heardOfSwarm(t, st, lead.ID)
	if len(heard) != 1 {
		t.Fatalf("the lead was told %d times: %q", len(heard), heard)
	}
	for _, want := range []string{"All 3 sessions", "Swarm cost limit reached ($5.50 of $5.00 used)", "swarm_max_cost_usd", "(a) finished", "(b) was stopped", "branch kaji/b", "still in its worktree", "(c) was not started"} {
		if !strings.Contains(heard[0], want) {
			t.Errorf("the message lacks %q: %s", want, heard[0])
		}
	}
	for _, id := range []string{lead.ID, b.ID} {
		if _, rows := limitRows(t, m, id); len(rows) != 1 || rows[0].Kind != protocol.LimitSwarmCost || rows[0].StopID == "" {
			t.Errorf("limits in the conversation of %s: %+v", id, rows)
		}
	}
	if snap, _ := m.Get(b.ID); snap.Status != protocol.SessionStatusError || !strings.HasPrefix(snap.LastError, "Swarm cost limit reached") {
		t.Errorf("the stopped worker: %s %q", snap.Status, snap.LastError)
	}
	for title, want := range map[string]string{"a": "queued started finished", "b": "queued started stopped", "c": "queued stopped"} {
		if got := eventKinds(t, st, title); got != want {
			t.Errorf("log of %s: %s, want %s", title, got, want)
		}
	}
	waitFor(t, "the swarm to be forgotten", func() bool { saved, _ := st.ListSwarms(); return len(m.Swarms()) == 0 && len(saved) == 0 })

	// A person can let the stopped worker go on by itself.
	snap, _ := m.Get(b.ID)
	if _, err := m.SetLimits(protocol.SessionLimitsSetRequest{SessionID: b.ID, StopID: snap.Limits.Stop.StopID, ContinueOnce: true}, ""); err != nil {
		t.Fatal(err)
	}
	if snap := waitSettled(t, m, b.ID); snap.LastError != "" {
		t.Errorf("after going on: %q", snap.LastError)
	}
}

func TestSwarmEndsWhenItsTimeIsOver(t *testing.T) {
	m, st, _ := budgetManager(t, protocol.DaemonConfig{})
	m.SetSwarmBudgetClock(5*time.Millisecond, 100*time.Millisecond)
	stops := make(chan *protocol.TurnLimit, 10)
	m.Subscribe("budget-test", Listener{OnSwarm: func(_ protocol.SwarmEvent, stop *protocol.TurnLimit) {
		if stop != nil {
			stops <- stop
		}
	}})
	lead := budgetSession(t, m, "", "Lead")
	w := budgetSession(t, m, lead.ID, "a")
	sw, err := m.OpenSwarm(store.Swarm{CallerSessionID: lead.ID, MaxMinutes: 5}, []store.SwarmTask{{Title: "a", Prompt: "p"}, {Title: "b", Prompt: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	// Nothing works yet, so no time passes.
	time.Sleep(150 * time.Millisecond)
	if b := m.SwarmBudget(sw.ID); b.Minutes != 0 || b.MaxMinutes != 5 {
		t.Fatalf("before any work: %+v", b)
	}
	_, queued, _, _ := m.SwarmState(sw.ID)
	m.PlaceSwarmTask(queued[0].ID, SwarmWorker{})
	m.editSwarmTask(queued[0].ID, func(s *store.FinishSubscription) bool { s.ChildSessionID = w.ID; return true })
	deliver(t, m, w.ID, "ask hang")
	waitFor(t, "the question", func() bool { snap, _ := m.Get(w.ID); return len(snap.PendingPermissions) == 1 })
	m.SwarmTaskStarted(queued[0].ID)
	// A look that began before the question may still count.
	time.Sleep(100 * time.Millisecond)
	asked := m.SwarmBudget(sw.ID)
	time.Sleep(300 * time.Millisecond)
	if b := m.SwarmBudget(sw.ID); b.Minutes != asked.Minutes || b.Stop != nil {
		t.Fatalf("waiting for the user counted: %+v, then %+v", asked, b)
	}
	snap, _ := m.Get(w.ID)
	if err := m.ResolvePermission(protocol.PermissionResponseRequest{SessionID: w.ID, PermissionID: snap.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message", func() bool {
		heard := heardOfSwarm(t, st, lead.ID)
		return len(heard) > 0 && strings.Contains(heard[len(heard)-1], "Swarm time limit reached (5 min)")
	})
	if got := eventKinds(t, st, "a"); got != "queued started stopped" {
		t.Errorf("log: %s", got)
	}
	if len(stops) != 1 {
		t.Fatalf("the budget was reported %d times", len(stops))
	}
	if stop := <-stops; stop.Limit != 5 {
		t.Errorf("stop = %+v", stop)
	}
}

func TestWorkerThatWaitsToTryAgainEndsWithItsBudget(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	m.SetSwarmBudgetClock(5*time.Millisecond, time.Minute)
	m.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{SwarmMaxMinutes: 1} })
	lead := createChild(t, m, "", "Lead")
	w := createChild(t, m, lead.ID, "a")
	swarmID, id := oneWorker(t, m, lead.ID, w.ID, nil)
	sp.failWith(w.ID, errors.New("connection reset"))
	sp.gate(w.ID)
	deliver(t, m, w.ID, "do a")
	waitFor(t, "some work", func() bool { return m.SwarmBudget(swarmID).Minutes > 0 })
	sp.release(w.ID)
	waitFor(t, "the pause", waitsToGoOn(m, id))
	m.SetSwarmBudgetClock(5*time.Millisecond, time.Millisecond)
	waitFor(t, "the message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if sub := m.taskNow(id); sub.ID != "" || m.AddSwarmTasks(swarmID, []store.SwarmTask{{Title: "late"}}) == nil {
		t.Fatalf("it goes on: %+v", sub)
	}
	if n := len(sp.requestsFor(w.ID)); n != 1 {
		t.Fatalf("%d turns", n)
	}
	if got := eventKinds(t, st, "a"); !strings.HasSuffix(got, " stopped") {
		t.Fatalf("log: %s", got)
	}
}

// budgetHost has one worker that works until it is told to stop.
type budgetHost struct {
	mu            sync.Mutex
	cost          float64
	deaf, stopped bool
}

func (h *budgetHost) IsLocal(id string) bool { return id == "" }
func (h *budgetHost) Call(_ context.Context, _, msg string, _, out any) error {
	time.Sleep(time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.deaf:
		return errors.New("connected host is not online")
	case msg == protocol.MsgAbortSessionReq:
		h.stopped = true
	case msg == protocol.MsgWaitForFinishReq:
		snap := protocol.SessionSnapshot{ID: "se-far", Title: "Far", Status: protocol.SessionStatusRunning, ActiveTurnID: "t", Usage: &protocol.SessionUsage{TotalCostUSD: h.cost}}
		if h.stopped {
			snap.Status, snap.ActiveTurnID = protocol.SessionStatusIdle, ""
		}
		*out.(*protocol.WaitForFinishResponse) = protocol.WaitForFinishResponse{TimedOut: !h.stopped, Canceled: h.stopped, LastMessage: "half done", Session: snap}
	}
	return nil
}

func TestBudgetStopsAWorkerOnAnotherHost(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	m.SetSwarmBudgetClock(5*time.Millisecond, time.Minute)
	m.SetBranchFetcher(func(_ context.Context, _ store.RemoteChild, branch string) (string, error) {
		return "FETCHED " + branch, nil
	})
	m.SetRemoteSessions(&budgetHost{cost: 1})
	lead := createChild(t, m, "", "Lead")
	far := &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "Far"}
	swarmID, _ := oneWorker(t, m, lead.ID, "kaji-far/se-far", far)
	waitFor(t, "its cost", func() bool { return m.SwarmBudget(swarmID).CostUSD == 1 })

	// The swarm and what it used are still known after a restart.
	m = restarted(t, st, sp)
	m.orch.remotePoll = time.Millisecond
	if b := m.SwarmBudget(swarmID); b.CostUSD != 1 {
		t.Fatalf("after the restart: %+v", b)
	}
	m.SetSwarmBudgetClock(5*time.Millisecond, time.Minute)
	m.SetBranchFetcher(func(_ context.Context, _ store.RemoteChild, branch string) (string, error) {
		return "FETCHED " + branch, nil
	})
	// The manager from before the restart still asks the first host.
	m.SetRemoteSessions(&budgetHost{cost: protocol.DefaultSwarmMaxCostUSD})
	waitFor(t, "the message", func() bool { m.CheckSwarmBudget(swarmID); return len(sp.requestsFor(lead.ID)) == 1 })
	got := sp.requestsFor(lead.ID)[0].Prompt
	for _, want := range []string{"(Far) was stopped", "FETCHED kaji/a", "half done", "(b) was not started"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message lacks %q: %s", want, got)
		}
	}
	if got := eventKinds(t, st, "a"); !strings.HasSuffix(got, " stopped") {
		t.Errorf("log: %s", got)
	}
}

func TestStoppedSwarmDoesNotWaitForAHostThatIsGone(t *testing.T) {
	m, sp, st := newOrchestrationManager(t)
	m.orch.remotePoll = time.Millisecond
	lead := createChild(t, m, "", "Lead")
	far := &store.RemoteChild{ServerID: "kaji-far", HostName: "far", SessionID: "se-far", Title: "Far"}
	swarmID, _ := oneWorker(t, m, lead.ID, "kaji-far/se-far", far)
	long := time.Now().Add(-swarmStopPatience - time.Second)
	m.orch.mu.Lock()
	sw := m.orch.swarms[swarmID]
	sw.Stop, sw.StoppedAt = &protocol.TurnLimit{StopID: "lim-1", Kind: protocol.LimitSwarmTime, Measure: protocol.LimitMeasureMinutes, Limit: 1, Used: 1}, &long
	if err := st.SaveSwarm(sw); err != nil {
		t.Error(err)
	}
	m.orch.mu.Unlock()

	// A daemon that starts in the middle of the stop goes on with it.
	m = restarted(t, st, sp)
	m.orch.remotePoll = time.Millisecond
	m.SetRemoteSessions(&budgetHost{deaf: true})
	if !m.CheckSwarmBudget(swarmID) {
		t.Fatal("the stop is forgotten")
	}
	waitFor(t, "the message", func() bool { return len(sp.requestsFor(lead.ID)) == 1 })
	if got := sp.requestsFor(lead.ID)[0].Prompt; !strings.Contains(got, "far could not be reached to stop it") {
		t.Fatalf("message: %s", got)
	}
}
