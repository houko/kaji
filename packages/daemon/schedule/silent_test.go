//go:build unix && !js

package schedule

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// testClock is a settable runner clock for the transient escalation tests.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// runAndSettle fires one manual run and waits until it has finished.
func (f *fixture) runAndSettle(t *testing.T, scheduleID string) protocol.ScheduleRun {
	t.Helper()
	started, err := f.runner.RunOnce(scheduleID)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		run, ok, err := f.st.GetScheduleRun(started.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ok && run.Status != protocol.ScheduleRunRunning {
			// finish saves the run and settles the schedule under one lock; wait for the schedule too.
			f.waitSchedule(t, scheduleID, func(sc protocol.Schedule) bool { return sc.LastStatus == run.Status })
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s did not finish: %+v", started.ID, run)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) settledReadSession(t *testing.T) protocol.SessionSnapshot {
	t.Helper()
	ag := f.idleSession(t)
	snap, err := f.sessions.ClearAttention(ag.ID)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestGateSkipStartsNothing(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "CI watch", Cron: "0 0 1 1 *", Prompt: "fix CI", Provider: "demo", Cwd: t.TempDir(),
		PreRun: &protocol.ScheduleHook{Command: "  echo all green; exit 2  "}, Silent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sc.PreRun == nil || sc.PreRun.Command != "echo all green; exit 2" {
		t.Fatalf("pre-run not normalized: %+v", sc.PreRun)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunSkipped || run.SessionID != "" || run.Summary != "all green" || run.Notified {
		t.Fatalf("skipped run: %+v", run)
	}
	if run.Hook == nil || run.Hook.Decision != protocol.ScheduleHookSkip || run.Hook.ExitCode != 2 {
		t.Fatalf("hook result: %+v", run.Hook)
	}
	got, _ := f.runner.Get(sc.ID)
	if got.RunCount != 0 || got.Completed || got.LastStatus != protocol.ScheduleRunSkipped {
		t.Fatalf("a skip must not count as a run: %+v", got)
	}
	if n := len(f.sessions.List("", true)); n != 0 {
		t.Fatalf("a skipped run started %d sessions", n)
	}
}

func TestGatePassDispatchesWithWorkspaceEnv(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	f.runner.SetWorkspaceOps(&fakeWorkspaces{dir: t.TempDir()})
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "gated", Cron: "0 0 1 1 *", Prompt: "hello", Provider: "demo", Cwd: t.TempDir(),
		PreRun: &protocol.ScheduleHook{Command: `test "$KAJI_RUN_WORKSPACE_ENV" = 1`, TimeoutMs: 10000},
	})
	if err != nil {
		t.Fatal(err)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunCompleted || run.SessionID == "" || run.Hook == nil || run.Hook.Decision != protocol.ScheduleHookRun {
		t.Fatalf("gated run did not dispatch: %+v hook %+v", run, run.Hook)
	}
	snap, _ := f.sessions.Get(run.SessionID)
	if _, ok := snap.Labels[protocol.LabelScheduleSilent]; ok || snap.Labels[protocol.LabelScheduleRun] != run.ID {
		t.Fatalf("a non-silent run's session labels: %+v", snap.Labels)
	}
}

func TestGateTransientFailureStaysQuietThenEscalatesDaily(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	clock := &testClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	f.runner.now = clock.Now
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "PR poll", Cron: "0 0 1 1 *", Prompt: "review", Provider: "demo", Cwd: t.TempDir(),
		PreRun: &protocol.ScheduleHook{Command: `echo "dial tcp: i/o timeout" >&2; exit 1`},
	})
	if err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		advance time.Duration
		alert   bool
	}{
		{0, false},
		{23 * time.Hour, false},
		{2 * time.Hour, true},
		{time.Hour, false},
		{24 * time.Hour, true},
	}
	for i, step := range steps {
		clock.Advance(step.advance)
		run := f.runAndSettle(t, sc.ID)
		if run.Status != protocol.ScheduleRunFailed || run.Hook == nil || !run.Hook.Transient || !strings.Contains(run.Error, "i/o timeout") {
			t.Fatalf("step %d: run %+v hook %+v", i, run, run.Hook)
		}
		if run.Notified != step.alert {
			t.Fatalf("step %d: notified = %v, want %v", i, run.Notified, step.alert)
		}
	}

	// A gate that passes ends the outage, so the next transient failure is quiet again.
	if _, err := f.runner.Update(func() protocol.Schedule {
		cur, _ := f.runner.Get(sc.ID)
		cur.PreRun = &protocol.ScheduleHook{Command: "exit 2"}
		return cur
	}()); err != nil {
		t.Fatal(err)
	}
	f.runAndSettle(t, sc.ID)
	if _, ok, _ := f.st.ScheduleHookOutage(sc.ID); ok {
		t.Fatal("a recovered gate left its outage open")
	}
}

func TestGateFailureAlertsHeartbeatSession(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	f := newFixture(t)
	ag := f.settledReadSession(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "gate", Cron: "0 0 1 1 *", Prompt: "check", TargetSessionID: ag.ID,
		PreRun: &protocol.ScheduleHook{Command: "echo 'HTTP 401: Bad credentials' >&2; exit 1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunFailed || !run.Notified || run.Hook.Transient {
		t.Fatalf("an auth failure must alert at once: %+v hook %+v", run, run.Hook)
	}
	snap, _ := f.sessions.Get(ag.ID)
	if !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionError {
		t.Fatalf("heartbeat session attention: %v/%q", snap.AttentionRequired, snap.AttentionReason)
	}
	if got, _ := f.runner.Get(sc.ID); got.Completed {
		t.Fatal("a failed gate must not complete the schedule")
	}
}

func TestSilentRoundStaysReadAndArchives(t *testing.T) {
	f := newFixture(t)
	ws := &fakeWorkspaces{dir: t.TempDir()}
	f.runner.SetWorkspaceOps(ws)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "quiet", Cron: "0 0 1 1 *", Prompt: "look for new issues", Provider: "demo",
		Cwd: t.TempDir(), Isolation: protocol.ScheduleIsolationLocal, Silent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunCompleted || !run.Quiet() {
		t.Fatalf("silent round: %+v", run)
	}
	snap, _ := f.sessions.Get(run.SessionID)
	if snap.AttentionRequired || !snap.Archived {
		t.Fatalf("quiet round session should be read and archived: attention=%v archived=%v", snap.AttentionRequired, snap.Archived)
	}
	if _, ok := snap.Labels[protocol.LabelScheduleSilent]; ok || snap.Labels[protocol.LabelScheduleRun] != run.ID {
		t.Fatalf("labels after the round: %+v", snap.Labels)
	}
	ws.mu.Lock()
	archived := append([]string(nil), ws.archived...)
	ws.mu.Unlock()
	if len(archived) != 1 || archived[0] != run.WorkspaceID {
		t.Fatalf("per-run workspace not archived: %v (run %s)", archived, run.WorkspaceID)
	}
	rows, _, _, err := f.st.FetchTimeline(run.SessionID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0].Item.Type != protocol.TimelineUserMessage || !strings.Contains(rows[0].Item.Text, "[Silent scheduled run]") || !strings.Contains(rows[0].Item.Text, "schedule_notify") {
		t.Fatal("the silent run instruction was not appended to the prompt")
	}
}

func TestSilentHeartbeatLeavesTargetRead(t *testing.T) {
	f := newFixture(t)
	ag := f.settledReadSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "beat", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID, Silent: true})
	if err != nil {
		t.Fatal(err)
	}
	run := f.runAndSettle(t, sc.ID)
	if !run.Quiet() {
		t.Fatalf("silent heartbeat round: %+v", run)
	}
	snap, _ := f.sessions.Get(ag.ID)
	if snap.AttentionRequired || snap.Archived {
		t.Fatalf("heartbeat target after a quiet round: attention=%v archived=%v", snap.AttentionRequired, snap.Archived)
	}
	if _, ok := snap.Labels[protocol.LabelScheduleSilent]; ok {
		t.Fatalf("silent label left on the target: %+v", snap.Labels)
	}
}

func TestSilentScheduleRunsNormallyWithoutNotifyTool(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	var asked [][2]string
	f.runner.SetNotifyAvailable(func(providerID, sessionID string) bool {
		mu.Lock()
		asked = append(asked, [2]string{providerID, sessionID})
		mu.Unlock()
		return false
	})
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "no tools", Cron: "0 0 1 1 *", Prompt: "look for new issues", Provider: "demo", Cwd: t.TempDir(), Silent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := f.runAndSettle(t, sc.ID)
	if run.Status != protocol.ScheduleRunCompleted || run.Silent || run.Quiet() {
		t.Fatalf("a run whose session cannot call schedule_notify must not be silent: %+v", run)
	}
	snap, _ := f.sessions.Get(run.SessionID)
	if !snap.AttentionRequired || snap.Archived {
		t.Fatalf("non-silent round session should notify and stay: attention=%v archived=%v", snap.AttentionRequired, snap.Archived)
	}
	if _, ok := snap.Labels[protocol.LabelScheduleSilent]; ok {
		t.Fatalf("silent label set on a non-silent round: %+v", snap.Labels)
	}
	rows, _, _, err := f.st.FetchTimeline(run.SessionID, 0, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || strings.Contains(rows[0].Item.Text, "schedule_notify") || strings.Contains(rows[0].Item.Text, "[Silent scheduled run]") {
		t.Fatal("the silent run instruction must be omitted when schedule_notify is unavailable")
	}
	if got, _ := f.runner.Get(sc.ID); !got.Silent {
		t.Fatal("the schedule's own silent setting must be kept")
	}

	// A heartbeat is checked against its target session's provider and launch config.
	ag := f.settledReadSession(t)
	beat, err := f.runner.Create(protocol.Schedule{Name: "beat", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID, Silent: true})
	if err != nil {
		t.Fatal(err)
	}
	if run := f.runAndSettle(t, beat.ID); run.Silent || run.Quiet() {
		t.Fatalf("heartbeat without schedule_notify must not be silent: %+v", run)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || asked[0] != [2]string{"demo", ""} || asked[1] != [2]string{ag.Provider, ag.ID} {
		t.Fatalf("notify availability checks: %v", asked)
	}
}

func TestScheduleNotifyAlertsSilentRound(t *testing.T) {
	mock := providers.NewMockProvider()
	mock.StepDelay = 300 * time.Millisecond
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	reg.Register(mock)
	f := newFixtureWith(t, reg)
	sc, err := f.runner.Create(protocol.Schedule{Name: "watch", Cron: "0 0 1 1 *", Prompt: "watch the build", Provider: "demo", Cwd: t.TempDir(), Silent: true, ArchiveOnFinish: true})
	if err != nil {
		t.Fatal(err)
	}
	started, err := f.runner.RunOnce(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.Notify(started.SessionID, "The main build is red"); err != nil {
		t.Fatal(err)
	}
	snap, _ := f.sessions.Get(started.SessionID)
	if !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionFinished {
		t.Fatalf("notify did not raise attention: %v/%q", snap.AttentionRequired, snap.AttentionReason)
	}
	f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	run, _, _ := f.st.GetScheduleRun(started.ID)
	if run.Status != protocol.ScheduleRunCompleted || !run.Notified || run.Quiet() {
		t.Fatalf("alerted round: %+v", run)
	}
	snap, _ = f.sessions.Get(started.SessionID)
	if !snap.AttentionRequired || snap.Archived {
		t.Fatalf("an alerted round must stay unread and visible: attention=%v archived=%v", snap.AttentionRequired, snap.Archived)
	}
	if _, err := f.runner.Notify(started.SessionID, "again"); err == nil {
		t.Fatal("notify after the run finished should fail")
	}
	other := f.idleSession(t)
	if _, err := f.runner.Notify(other.ID, "hi"); err == nil {
		t.Fatal("notify from a session no schedule started should fail")
	}
}
