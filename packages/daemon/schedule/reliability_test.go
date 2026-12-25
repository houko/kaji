//go:build !js

package schedule

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeClock is the runner's clock in tests that step through deferral backoff.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
	return c.t
}

func (f *fixture) useClock(t *testing.T) *fakeClock {
	t.Helper()
	clk := &fakeClock{t: time.Now().UTC().Round(0)}
	f.runner.now = clk.Now
	return clk
}

// busySession returns a session whose demo turn never finishes until it is aborted.
func (f *fixture) busySession(t *testing.T) protocol.SessionSnapshot {
	t.Helper()
	ag := f.idleSession(t)
	if _, err := f.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	return ag
}

func (f *fixture) abortAndWait(t *testing.T, sessionID string) {
	t.Helper()
	if err := f.sessions.Abort(sessionID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := f.sessions.WaitForFinish(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) runs(t *testing.T, scheduleID string) []protocol.ScheduleRun {
	t.Helper()
	runs, err := f.runner.Logs(scheduleID, 50)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

func (f *fixture) waitRuntime(t *testing.T, cond func(protocol.ScheduleRuntimeSnapshot) bool) protocol.ScheduleRuntimeSnapshot {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		snap := f.runner.Runtime()
		if cond(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("runtime did not reach expected state: %+v", snap)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A heartbeat due while its session works is deferred with growing backoff instead of failing, leaves no run record, and runs once the session is free.
func TestHeartbeatDefersWhileSessionBusy(t *testing.T) {
	f := newFixture(t)
	clk := f.useClock(t)
	ag := f.busySession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}

	start := clk.Now()
	f.runner.fire(sc.ID)
	got, _ := f.runner.Get(sc.ID)
	if d := got.Deferred; d == nil || d.Count != 1 || d.LastReason != protocol.ScheduleDeferSessionRunning || !d.Since.Equal(start) || !d.RetryAt.Equal(start.Add(time.Minute)) {
		t.Fatalf("first deferral: %+v", got.Deferred)
	}
	if got.RunCount != 0 || got.LastStatus != "" || len(f.runs(t, sc.ID)) != 0 {
		t.Fatalf("a deferral must not record a run: %+v", got)
	}
	if rt := f.runner.Runtime(); !slices.Equal(rt.Deferred, []string{sc.ID}) || rt.SlotsInUse != 0 {
		t.Fatalf("runtime after deferral: %+v", rt)
	}

	// Not due yet: the tick leaves it alone.
	f.runner.reconcile(clk.Advance(30*time.Second), false)
	if got, _ := f.runner.Get(sc.ID); got.Deferred.Count != 1 {
		t.Fatalf("retried before its backoff elapsed: %+v", got.Deferred)
	}
	// Due while still busy: deferred again with a doubled delay.
	now := clk.Advance(30 * time.Second)
	f.runner.reconcile(now, false)
	got, _ = f.runner.Get(sc.ID)
	if d := got.Deferred; d.Count != 2 || !d.Since.Equal(start) || !d.RetryAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("second deferral: %+v", got.Deferred)
	}

	// A manual run is not deferred: it fails at once without a record.
	if _, err := f.runner.RunOnce(sc.ID); err == nil {
		t.Fatal("a manual run into a busy session succeeded")
	}
	if n := len(f.runs(t, sc.ID)); n != 0 {
		t.Fatalf("a refused manual run left %d records", n)
	}

	// The session is free and the retry is due: the run reaches it and the deferral ends.
	f.abortAndWait(t, ag.ID)
	f.runner.reconcile(clk.Advance(2*time.Minute), false)
	got = f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got.Deferred != nil || got.LastStatus != protocol.ScheduleRunCompleted {
		t.Fatalf("after the retry ran: %+v", got)
	}
	if rt := f.runner.Runtime(); len(rt.Deferred) != 0 {
		t.Fatalf("runtime still lists the deferral: %+v", rt)
	}
}

// Someone who just messaged the session keeps its heartbeats away for a minute; a manual run is the user's own request and goes through.
func TestHeartbeatYieldsToRecentUserInput(t *testing.T) {
	f := newFixture(t)
	clk := f.useClock(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.NoteUserInput(ag.ID)
	f.runner.fire(sc.ID)
	got, _ := f.runner.Get(sc.ID)
	if got.Deferred == nil || got.Deferred.LastReason != protocol.ScheduleDeferUserActive {
		t.Fatalf("deferral after user input: %+v", got.Deferred)
	}
	if _, err := f.runner.RunOnce(sc.ID); err != nil {
		t.Fatalf("manual run while the user is active: %v", err)
	}
	got = f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got.Deferred != nil {
		t.Fatalf("a run that reached the session keeps the deferral: %+v", got.Deferred)
	}

	// A minute later the conversation no longer holds the heartbeat back.
	clk.Advance(userActiveWindow)
	f.runner.fire(sc.ID)
	got = f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 2 })
	if got.Deferred != nil {
		t.Fatalf("deferred after the active window: %+v", got.Deferred)
	}
}

// Pausing a deferred schedule drops its deferral.
func TestPauseClearsDeferral(t *testing.T) {
	f := newFixture(t)
	ag := f.busySession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	edited, _ := f.runner.Get(sc.ID)
	edited.Name = "Renamed"
	if kept, err := f.runner.Update(edited); err != nil || kept.Deferred == nil {
		t.Fatalf("an edit dropped the daemon-owned deferral: %+v %v", kept.Deferred, err)
	}
	paused, err := f.runner.SetPaused(sc.ID, true)
	if err != nil || paused.Deferred != nil {
		t.Fatalf("paused schedule keeps its deferral: %+v %v", paused.Deferred, err)
	}
	f.abortAndWait(t, ag.ID)
}

// Runs past the concurrency cap wait in the order they came due and start as slots free up; manual runs are refused while every slot is taken.
func TestRunSlotsCapAndWaitInOrder(t *testing.T) {
	f := newFixture(t)
	f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{MaxConcurrentRuns: 1} })
	var pushes []protocol.ScheduleRuntimeSnapshot
	var mu sync.Mutex
	f.runner.SetRuntimeListener(func(s protocol.ScheduleRuntimeSnapshot) {
		mu.Lock()
		pushes = append(pushes, s)
		mu.Unlock()
	})
	cwd := t.TempDir()
	mk := func(name, prompt string) protocol.Schedule {
		sc, err := f.runner.Create(protocol.Schedule{Name: name, Cron: "0 0 1 1 *", Prompt: prompt, Provider: "demo", Cwd: cwd})
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	long, b, c := mk("long", "hang forever"), mk("b", "hello"), mk("c", "hello")

	run, err := f.runner.RunOnce(long.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(b.ID)
	f.runner.fire(c.ID)
	f.runner.fire(b.ID)
	rt := f.runner.Runtime()
	if rt.SlotsInUse != 1 || rt.MaxConcurrentRuns != 1 || !slices.Equal(rt.Waiting, []string{b.ID, c.ID}) {
		t.Fatalf("runtime with a full cap: %+v", rt)
	}
	if len(rt.InFlight) != 1 || rt.InFlight[0].ScheduleID != long.ID || rt.InFlight[0].RunID != run.ID || rt.InFlight[0].Phase != protocol.ScheduleRunPhaseRunning {
		t.Fatalf("in-flight runs: %+v", rt.InFlight)
	}
	if _, err := f.runner.RunOnce(c.ID); err == nil {
		t.Fatal("a manual run took a slot past the cap")
	}
	mu.Lock()
	if n := len(pushes); n == 0 || len(pushes[n-1].Waiting) != 2 {
		t.Fatalf("runtime pushes: %+v", pushes)
	}
	mu.Unlock()

	// The long run ends (as when the stall watchdog stops its turn): its slot goes to b, then to c.
	f.abortAndWait(t, run.SessionID)
	f.waitSchedule(t, c.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	bRuns, cRuns := f.runs(t, b.ID), f.runs(t, c.ID)
	if len(bRuns) != 1 || len(cRuns) != 1 || bRuns[0].FinishedAt == nil || cRuns[0].StartedAt.Before(*bRuns[0].FinishedAt) {
		t.Fatalf("waiting runs did not run one at a time in order: b=%+v c=%+v", bRuns, cRuns)
	}
	f.waitRuntime(t, func(s protocol.ScheduleRuntimeSnapshot) bool { return s.SlotsInUse == 0 && len(s.Waiting) == 0 })
}

// Waking from sleep after a fire was due runs the schedule once, however many slots were missed.
func TestReconcileRunsMissedFireOnce(t *testing.T) {
	f := newFixture(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "hourly", EveryMs: int64(time.Hour / time.Millisecond), Prompt: "hello", Provider: "demo", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	next := *sc.NextRunAt
	f.runner.reconcile(next.Add(-time.Minute), true)
	if n := len(f.runs(t, sc.ID)); n != 0 {
		t.Fatalf("a sleep that missed nothing ran the schedule %d times", n)
	}
	f.runner.reconcile(next.Add(3*time.Hour), true)
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.RunCount == 1 })
	if got.NextRunAt == nil || !got.NextRunAt.After(time.Now()) {
		t.Fatalf("the next fire was not recomputed: %+v", got.NextRunAt)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(f.runs(t, sc.ID)); n != 1 {
		t.Fatalf("missed slots replayed: %d runs", n)
	}
}

// A monthly schedule on the 31st still runs in short months.
func TestMonthlyScheduleClampsToMonthEnd(t *testing.T) {
	spec, err := scheduleSpec(protocol.Schedule{Cron: "0 9 31 * *", Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	got := spec.Next(time.Date(2027, time.February, 1, 0, 0, 0, 0, time.UTC))
	if want := time.Date(2027, time.February, 28, 9, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("next fire = %s, want %s", got, want)
	}
}

// Schedule runs send the schedules stall limit with their prompt; 0 leaves the daemon's turn_stall_minutes.
func TestStallOverrideFollowsSchedulesConfig(t *testing.T) {
	f := newFixture(t)
	if got := f.runner.stallOverride(); got == nil || *got != protocol.DefaultScheduleStallMinutes {
		t.Fatalf("default override = %v", got)
	}
	f.runner.SetLimits(func() protocol.SchedulesConfig { return protocol.SchedulesConfig{StallMinutes: 0} })
	if got := f.runner.stallOverride(); got != nil {
		t.Fatalf("override with stall_minutes 0 = %d, want none", *got)
	}
}

// A deferred run that is finally settled ends the deferral whatever its outcome, here a pre-run gate that skips it, so the next reconcile tick does not run it again.
func TestSettledRunEndsDeferral(t *testing.T) {
	f := newFixture(t)
	clk := f.useClock(t)
	ag := f.busySession(t)
	sc, err := f.runner.Create(protocol.Schedule{
		Name: "Check in", Cron: "0 0 1 1 *", Prompt: "status?", TargetSessionID: ag.ID,
		PreRun: &protocol.ScheduleHook{Command: "exit 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	if got, _ := f.runner.Get(sc.ID); got.Deferred == nil {
		t.Fatal("the run into a busy session was not deferred")
	}
	f.abortAndWait(t, ag.ID)
	f.runner.reconcile(clk.Advance(time.Minute), false)
	got := f.waitSchedule(t, sc.ID, func(s protocol.Schedule) bool { return s.LastStatus == protocol.ScheduleRunSkipped })
	if got.Deferred != nil {
		t.Fatalf("a settled run kept the deferral: %+v", got.Deferred)
	}
	f.waitRuntime(t, func(rt protocol.ScheduleRuntimeSnapshot) bool { return rt.SlotsInUse == 0 })
	f.runner.reconcile(clk.Advance(30*time.Second), false)
	f.waitRuntime(t, func(rt protocol.ScheduleRuntimeSnapshot) bool { return rt.SlotsInUse == 0 })
	if n := len(f.runs(t, sc.ID)); n != 1 {
		t.Fatalf("the deferral was retried after it was settled: %d runs", n)
	}
}

// A fire that overlaps the schedule's own run in flight is skipped, not deferred: the session is busy with that very run.
func TestOverlappingFireIsNotDeferred(t *testing.T) {
	f := newFixture(t)
	ag := f.idleSession(t)
	sc, err := f.runner.Create(protocol.Schedule{Name: "Long round", Cron: "0 0 1 1 *", Prompt: "hang forever", TargetSessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	f.runner.fire(sc.ID)
	f.waitRuntime(t, func(rt protocol.ScheduleRuntimeSnapshot) bool { return rt.SlotsInUse == 1 })
	f.runner.fire(sc.ID)
	if got, _ := f.runner.Get(sc.ID); got.Deferred != nil {
		t.Fatalf("an overlapping fire deferred the schedule: %+v", got.Deferred)
	}
	if rt := f.runner.Runtime(); len(rt.Deferred) != 0 || rt.SlotsInUse != 1 {
		t.Fatalf("runtime after an overlapping fire: %+v", rt)
	}
	f.abortAndWait(t, ag.ID)
	f.waitRuntime(t, func(rt protocol.ScheduleRuntimeSnapshot) bool { return rt.SlotsInUse == 0 })
}
