//go:build !js

package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStallCounterRearmsOnProgress(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	c := newStallCounter(3*time.Minute, time.Minute, 30*time.Second, t0)
	if c.tick(at(60), false) || c.tick(at(120), false) {
		t.Fatal("expired before the limit")
	}
	c.progress(at(150))
	// Only the 30s after the progress event count in the slice that holds it.
	for _, sec := range []int{180, 240, 300} {
		if c.tick(at(sec), false) {
			t.Fatalf("expired at %ds, %v after progress", sec, at(sec).Sub(at(150)))
		}
	}
	if !c.tick(at(360), false) {
		t.Fatal("did not expire 3.5 minutes after the last progress")
	}
}

func TestStallCounterPausedSlicesDoNotCount(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	c := newStallCounter(2*time.Minute, time.Minute, 30*time.Second, t0)
	now := t0
	for i := 0; i < 30; i++ {
		now = now.Add(time.Minute)
		if c.tick(now, true) {
			t.Fatal("expired while paused")
		}
	}
	now = now.Add(time.Minute)
	if c.tick(now, false) {
		t.Fatal("expired one counted minute after the pause")
	}
	now = now.Add(time.Minute)
	if !c.tick(now, false) {
		t.Fatal("did not expire after two counted minutes")
	}
}

func TestStallCounterSkipsSystemSleep(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	c := newStallCounter(2*time.Minute, time.Minute, 30*time.Second, t0)
	if c.tick(t0.Add(time.Minute), false) {
		t.Fatal("expired after one minute")
	}
	// The laptop lid was closed for eight hours: the slice overran by far more than the suspend gap.
	woke := t0.Add(8 * time.Hour)
	if c.tick(woke, false) {
		t.Fatal("a slice spanning system sleep counted toward the limit")
	}
	// A slice that overruns by less than the gap is ordinary scheduling delay and counts.
	if !c.tick(woke.Add(time.Minute+20*time.Second), false) {
		t.Fatal("did not expire after two counted minutes")
	}
}

// stallProvider hangs on prompts containing "hang" with a running Bash tool, asks for permission on "ask", and answers anything else at once.
type stallProvider struct {
	ignoreCancel bool
	release      chan struct{}
	returned     chan struct{}

	mu     sync.Mutex
	closes int
}

func newStallProvider(ignoreCancel bool) *stallProvider {
	return &stallProvider{ignoreCancel: ignoreCancel, release: make(chan struct{}), returned: make(chan struct{})}
}

func (p *stallProvider) ID() string { return "stall-test" }
func (p *stallProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "stall-test", Status: protocol.ProviderStatusReady, Enabled: true}
}
func (p *stallProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (p *stallProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *stallProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	switch {
	case strings.Contains(req.Prompt, "hang"):
		sink.OnToolCallStart("call-hang", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "tail -f build.log"})
		if p.ignoreCancel {
			defer close(p.returned)
			<-p.release
		} else {
			<-ctx.Done()
		}
		return providers.TurnResult{}, ctx.Err()
	case strings.Contains(req.Prompt, "ask"):
		if _, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash", Title: "Run tests"}); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

// CloseSession implements providers.SessionCloser; it does not release a hung turn, like a harness that stopped responding.
func (p *stallProvider) CloseSession(string) {
	p.mu.Lock()
	p.closes++
	p.mu.Unlock()
}

func (p *stallProvider) closeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closes
}

// newStallTestManager runs the stall watchdog with a 40ms "minute" and 5ms slices, and the daemon limit set to minutes.
func newStallTestManager(t *testing.T, prov *stallProvider, minutes int) *Manager {
	t.Helper()
	mgr, _ := newRewindTestManager(t, prov)
	mgr.stall.minute = 40 * time.Millisecond
	mgr.stall.slice = 5 * time.Millisecond
	mgr.stall.suspendGap = time.Hour
	mgr.stall.grace = 50 * time.Millisecond
	mgr.SetTurnStallMinutes(func() int { return minutes })
	return mgr
}

func createStallSession(t *testing.T, mgr *Manager) protocol.SessionSnapshot {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "stall-test", Title: "Stall session"}})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

func send(t *testing.T, mgr *Manager, req protocol.SendSessionMessageRequest) {
	t.Helper()
	if _, err := mgr.SendMessage(req); err != nil {
		t.Fatal(err)
	}
}

func stallRows(t *testing.T, mgr *Manager, sessionID string) []protocol.TimelineRow {
	t.Helper()
	var out []protocol.TimelineRow
	for _, r := range activeRows(t, mgr, sessionID) {
		if r.Item.Type == protocol.TimelineError && r.Item.ErrorCode == protocol.ErrorCodeTurnStalled {
			out = append(out, r)
		}
	}
	return out
}

// requireToolsSettled fails if a tool row of the session is still shown as running.
func requireToolsSettled(t *testing.T, mgr *Manager, sessionID string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, sessionID) {
		if r.Item.Type == protocol.TimelineToolCall && r.Item.ToolStatus != protocol.ToolCallCanceled {
			t.Fatalf("tool %s left %q after the stalled turn stopped", r.Item.ToolName, r.Item.ToolStatus)
		}
	}
}

// requireStillRunning fails unless the session is still running after several stall limits.
func requireStillRunning(t *testing.T, mgr *Manager, sessionID string) {
	t.Helper()
	time.Sleep(400 * time.Millisecond)
	snap, _ := mgr.Get(sessionID)
	if snap.Status != protocol.SessionStatusRunning {
		t.Fatalf("status = %s (%s), want running", snap.Status, snap.LastError)
	}
}

// waitPendingPermission waits for the session's turn to ask for permission.
func waitPendingPermission(t *testing.T, mgr *Manager, sessionID string) protocol.SessionPermissionRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if snap, _ := mgr.Get(sessionID); len(snap.PendingPermissions) > 0 {
			return snap.PendingPermissions[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the turn never asked for permission")
	return protocol.SessionPermissionRequest{}
}

func TestTurnStallAbortsHungTurn(t *testing.T) {
	prov := newStallProvider(false)
	mgr := newStallTestManager(t, prov, 1)
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	if _, ok := mgr.LastProgressAt(ag.ID); !ok {
		t.Fatal("LastProgressAt reports no watched turn while one runs")
	}
	waitTurnFinished(t, mgr, ag.ID)

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusError || snap.LastError != "No progress for 1 min — turn stopped (in-flight tools: Bash)" {
		t.Fatalf("status = %s, lastError = %q", snap.Status, snap.LastError)
	}
	rows := stallRows(t, mgr, ag.ID)
	if len(rows) != 1 {
		t.Fatalf("got %d stalled rows, want 1", len(rows))
	}
	if st := rows[0].Item.Stall; st == nil || st.Minutes != 1 || len(st.InFlightTools) != 1 || st.InFlightTools[0] != "Bash" {
		t.Fatalf("stall details = %+v", rows[0].Item.Stall)
	}
	requireToolsSettled(t, mgr, ag.ID)
	if n := prov.closeCount(); n != 0 {
		t.Fatalf("a provider that honored the interrupt had its session closed %d times", n)
	}
	if _, ok := mgr.LastProgressAt(ag.ID); ok {
		t.Fatal("LastProgressAt still reports the finished turn")
	}
}

func TestTurnStallForceClosesIgnoredInterrupt(t *testing.T) {
	prov := newStallProvider(true)
	mgr := newStallTestManager(t, prov, 1)
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	waitTurnFinished(t, mgr, ag.ID)

	snap, _ := mgr.Get(ag.ID)
	if snap.Status != protocol.SessionStatusError || len(stallRows(t, mgr, ag.ID)) != 1 {
		t.Fatalf("status = %s (%s), want a stalled error", snap.Status, snap.LastError)
	}
	requireToolsSettled(t, mgr, ag.ID)
	if n := prov.closeCount(); n != 1 {
		t.Fatalf("closed the provider session %d times, want 1", n)
	}

	// The next send starts a fresh turn instead of queueing behind the hung one.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello"})
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || len(snap.QueuedMessages) != 0 {
		t.Fatalf("follow-up: status = %s, queued = %d", snap.Status, len(snap.QueuedMessages))
	}

	// When the hung provider call finally returns, the already settled turn stays settled.
	close(prov.release)
	<-prov.returned
	time.Sleep(50 * time.Millisecond)
	if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle || snap.LastError != "" {
		t.Fatalf("late return: status = %s, lastError = %q", snap.Status, snap.LastError)
	}
	if n := len(stallRows(t, mgr, ag.ID)); n != 1 {
		t.Fatalf("late return added stalled rows: %d", n)
	}
}

func TestTurnStallPausedWhileWaitingForPermission(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 1)
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask"})
	perm := waitPendingPermission(t, mgr, ag.ID)
	requireStillRunning(t, mgr, ag.ID)

	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: perm.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if snap, _ := mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle {
		t.Fatalf("status = %s (%s), want idle", snap.Status, snap.LastError)
	}
}

func TestTurnStallPausedWhileBackgroundWorkRuns(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 1)
	ag := createStallSession(t, mgr)
	if err := mgr.SetDaemonBackgroundWork(DaemonBackgroundWork{SessionID: ag.ID, Namespace: "test", ID: "build", Kind: protocol.BackgroundWorkKindOther, Description: "Build", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang"})
	requireStillRunning(t, mgr, ag.ID)

	// Once the background work ends, the silent turn stalls.
	mgr.RemoveDaemonBackgroundWork(ag.ID, "test", "build")
	waitTurnFinished(t, mgr, ag.ID)
	if n := len(stallRows(t, mgr, ag.ID)); n != 1 {
		t.Fatalf("got %d stalled rows after the background work ended, want 1", n)
	}
}

func TestTurnStallLimitAndOverride(t *testing.T) {
	zero, one := 0, 1
	cases := []struct {
		name     string
		minutes  int
		override *int
		stalls   bool
	}{
		{name: "disabled by config", minutes: 0, stalls: false},
		{name: "disabled for one turn", minutes: 1, override: &zero, stalls: false},
		{name: "enabled for one turn", minutes: 0, override: &one, stalls: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newStallTestManager(t, newStallProvider(false), tc.minutes)
			ag := createStallSession(t, mgr)
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang", TurnStallMinutes: tc.override})
			if tc.stalls {
				waitTurnFinished(t, mgr, ag.ID)
				if n := len(stallRows(t, mgr, ag.ID)); n != 1 {
					t.Fatalf("got %d stalled rows, want 1", n)
				}
				return
			}
			requireStillRunning(t, mgr, ag.ID)
			if _, ok := mgr.LastProgressAt(ag.ID); ok {
				t.Fatal("LastProgressAt reports a watchdog for an unwatched turn")
			}
			if err := mgr.Abort(ag.ID); err != nil {
				t.Fatal(err)
			}
			waitTurnFinished(t, mgr, ag.ID)
		})
	}
}

func TestTurnStallOverrideIsValidated(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 1)
	ag := createStallSession(t, mgr)
	tooLong := protocol.MaxTurnStallMinutes + 1
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello", TurnStallMinutes: &tooLong}); err == nil {
		t.Fatal("accepted a stall limit above the maximum")
	}
}

func TestTurnStallOverrideSurvivesTheQueue(t *testing.T) {
	mgr := newStallTestManager(t, newStallProvider(false), 0)
	ag := createStallSession(t, mgr)
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "ask"})
	perm := waitPendingPermission(t, mgr, ag.ID)
	one := 1
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang", TurnStallMinutes: &one})
	snap, _ := mgr.Get(ag.ID)
	if len(snap.QueuedMessages) != 1 || snap.QueuedMessages[0].TurnStallMinutes == nil {
		t.Fatalf("queued = %+v", snap.QueuedMessages)
	}
	if err := mgr.ResolvePermission(protocol.PermissionResponseRequest{SessionID: ag.ID, PermissionID: perm.ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for len(stallRows(t, mgr, ag.ID)) == 0 {
		if ctx.Err() != nil {
			t.Fatal("the queued turn with a stall limit never stalled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hungCompactor never finishes a compaction, and ignores the interrupt when ignoreCancel is set.
type hungCompactor struct {
	*stallProvider
}

func (p hungCompactor) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsCompaction: true}
}

func (p hungCompactor) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	res, err := p.stallProvider.RunTurn(ctx, req, sink)
	res.Persistence = &protocol.SessionPersistenceHandle{Provider: p.ID(), ProviderSessionID: "s"}
	return res, err
}

func (p hungCompactor) Compact(ctx context.Context, _ providers.CompactRequest, _ providers.EventSink) (providers.TurnResult, error) {
	if p.ignoreCancel {
		defer close(p.returned)
		<-p.release
	} else {
		<-ctx.Done()
	}
	return providers.TurnResult{}, ctx.Err()
}

func TestStalledCompactionFails(t *testing.T) {
	for _, ignoreCancel := range []bool{false, true} {
		prov := newStallProvider(ignoreCancel)
		mgr, _ := newRewindTestManager(t, hungCompactor{prov})
		mgr.stall.minute, mgr.stall.slice, mgr.stall.suspendGap, mgr.stall.grace = 40*time.Millisecond, 5*time.Millisecond, time.Hour, 50*time.Millisecond
		mgr.SetTurnStallMinutes(func() int { return 1 })
		ag := createStallSession(t, mgr)
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello"})
		waitTurnFinished(t, mgr, ag.ID)
		if resp, err := mgr.Compact(protocol.SessionCompactRequest{SessionID: ag.ID}); err != nil || resp.Unsupported {
			t.Fatalf("compact = %+v, %v", resp, err)
		}
		waitTurnFinished(t, mgr, ag.ID)

		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusError || !strings.HasPrefix(snap.LastError, "No progress for 1 min") {
			t.Fatalf("ignoreCancel %v: status = %s, lastError = %q", ignoreCancel, snap.Status, snap.LastError)
		}
		found := false
		for _, r := range activeRows(t, mgr, ag.ID) {
			if r.Item.Type == protocol.TimelineCompaction {
				found = true
				if r.Item.Streaming || r.Item.Compaction.Error == "" {
					t.Fatalf("ignoreCancel %v: the compaction row did not settle: %+v", ignoreCancel, r.Item)
				}
			}
		}
		if !found {
			t.Fatal("no compaction row")
		}
		if _, ok := mgr.LastProgressAt(ag.ID); ok {
			t.Fatal("the settled compaction is still watched")
		}
		// The session takes the next prompt.
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hello"})
		waitTurnFinished(t, mgr, ag.ID)
		if snap, _ = mgr.Get(ag.ID); snap.Status != protocol.SessionStatusIdle {
			t.Fatalf("follow-up: status = %s (%s)", snap.Status, snap.LastError)
		}
		if ignoreCancel {
			close(prov.release)
			<-prov.returned
		}
	}
}
