//go:build !js

package schedule

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/cronwake"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Run slots, busy deferral and wake-up reconciliation, as Cindy's maker-scheduler (maxConcurrentRuns, consecutiveDeferrals, SUSPEND_GAP_MS). Every in-flight run holds a slot: a heartbeat never waits in its session's prompt queue (it is deferred instead), so no run sits on a slot without working, and a run the stall watchdog stops gives its slot back when its turn settles.

// userActiveWindow is how long after someone messages a session its heartbeats are deferred, so a scheduled prompt does not cut into a conversation.
const userActiveWindow = time.Minute

// inflightRun is the run a schedule has in flight.
type inflightRun struct {
	runID     string
	sessionID string
	phase     string
	startedAt time.Time
}

// errBusy is a heartbeat target that cannot take a prompt now; reason is a protocol.ScheduleDefer* value.
type errBusy struct {
	sessionID string
	reason    string
}

func (e errBusy) Error() string {
	switch e.reason {
	case protocol.ScheduleDeferUsageLimit:
		return fmt.Sprintf("session %s is waiting for its usage limit to reset", e.sessionID)
	case protocol.ScheduleDeferUserActive:
		return fmt.Sprintf("session %s was messaged within the last minute", e.sessionID)
	}
	return fmt.Sprintf("session %s is busy with another turn", e.sessionID)
}

// SetLimits registers the source of the daemon's schedules settings; it is read whenever a run asks for a slot or starts a turn.
func (r *Runner) SetLimits(fn func() protocol.SchedulesConfig) {
	r.mu.Lock()
	r.limits = fn
	r.mu.Unlock()
}

// LimitsChanged lets waiting runs take slots a raised cap freed.
func (r *Runner) LimitsChanged() {
	r.releaseSlot()
}

// SetRuntimeListener sets the callback that hears every change of the runtime snapshot.
func (r *Runner) SetRuntimeListener(fn func(protocol.ScheduleRuntimeSnapshot)) {
	r.mu.Lock()
	r.onRuntime = fn
	r.mu.Unlock()
}

// NoteUserInput records that someone sent the session a message now; its heartbeats are deferred for userActiveWindow.
func (r *Runner) NoteUserInput(sessionID string) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.userInput) > 64 && (r.lastUserInputPrune.IsZero() || now.Sub(r.lastUserInputPrune) >= userActiveWindow || now.Before(r.lastUserInputPrune)) {
		for id, at := range r.userInput {
			if now.Sub(at) >= userActiveWindow {
				delete(r.userInput, id)
			}
		}
		r.lastUserInputPrune = now
	}
	r.userInput[sessionID] = now
}

func (r *Runner) config() protocol.SchedulesConfig {
	r.mu.Lock()
	fn := r.limits
	r.mu.Unlock()
	if fn == nil {
		return protocol.SchedulesConfig{StallMinutes: protocol.DefaultScheduleStallMinutes}
	}
	return fn()
}

func (r *Runner) maxRunsLocked() int {
	if r.limits == nil {
		return protocol.DefaultScheduleMaxConcurrentRuns
	}
	return r.limits().EffectiveMaxConcurrentRuns()
}

// stallOverride is the turn stall limit sent with each run's prompt; nil leaves the daemon's turn_stall_minutes.
func (r *Runner) stallOverride() *int {
	if m := r.config().StallMinutes; m > 0 {
		return &m
	}
	return nil
}

// sessionBusy reports why the session cannot take a prompt now: it is working on a turn, or it waits for its usage limit to reset (a new prompt would hit the same limit and cancel the continuation it waits for).
func (r *Runner) sessionBusy(snap protocol.SessionSnapshot) string {
	if snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing {
		return protocol.ScheduleDeferSessionRunning
	}
	if _, waiting := r.sessions.PendingResume(snap.ID); waiting {
		return protocol.ScheduleDeferUsageLimit
	}
	return ""
}

// busyReason reports why a heartbeat run should not prompt its session now. A scheduled run also yields to someone who just messaged the session; a manual run is the user's own request and does not. A missing or archived target is not busy: dispatch completes the schedule.
func (r *Runner) busyReason(sc protocol.Schedule, manual bool) string {
	if !sc.TargetsSession() {
		return ""
	}
	snap, ok := r.sessions.Get(sc.TargetSessionID)
	if !ok || snap.Archived || snap.Status == protocol.SessionStatusClosed {
		return ""
	}
	if reason := r.sessionBusy(snap); reason != "" || manual {
		return reason
	}
	r.mu.Lock()
	at, ok := r.userInput[snap.ID]
	r.mu.Unlock()
	if ok && r.now().Sub(at) < userActiveWindow {
		return protocol.ScheduleDeferUserActive
	}
	return ""
}

// queuedPrompt returns the ID of the queued message carrying body, or "" when the prompt started a turn.
func queuedPrompt(ag protocol.SessionSnapshot, body string) string {
	for _, q := range ag.QueuedMessages {
		if q.Text == body {
			return q.ID
		}
	}
	return ""
}

// takeSlot gives the run a slot. A schedule with a run in flight gets none and an error. When every slot is taken a manual run gets an error and a scheduled one waits for a free slot; neither takes one.
func (r *Runner) takeSlot(sc protocol.Schedule, run protocol.ScheduleRun, manual bool) (bool, error) {
	r.mu.Lock()
	if r.inflight[sc.ID] != nil {
		r.mu.Unlock()
		return false, fmt.Errorf("schedule %q already has a running run", sc.ID)
	}
	if limit := r.maxRunsLocked(); len(r.inflight) >= limit {
		if manual {
			r.mu.Unlock()
			return false, fmt.Errorf("all %d schedule run slots are in use; run it again when a run finishes", limit)
		}
		if !slices.Contains(r.waiting, sc.ID) {
			r.waiting = append(r.waiting, sc.ID)
		}
		r.mu.Unlock()
		r.pushRuntime()
		return false, nil
	}
	phase := protocol.ScheduleRunPhaseRunning
	if sc.PreRun != nil {
		phase = protocol.ScheduleRunPhaseGating
	}
	r.inflight[sc.ID] = &inflightRun{runID: run.ID, phase: phase, startedAt: run.StartedAt}
	r.mu.Unlock()
	r.pushRuntime()
	return true, nil
}

// setWorking moves the schedule's run to its session's turn.
func (r *Runner) setWorking(scheduleID, sessionID string) {
	r.mu.Lock()
	f := r.inflight[scheduleID]
	changed := f != nil && (f.phase != protocol.ScheduleRunPhaseRunning || f.sessionID != sessionID)
	if changed {
		f.phase, f.sessionID = protocol.ScheduleRunPhaseRunning, sessionID
	}
	r.mu.Unlock()
	if changed {
		r.pushRuntime()
	}
}

func (r *Runner) dropWaitingLocked(scheduleID string) {
	r.waiting = slices.DeleteFunc(r.waiting, func(id string) bool { return id == scheduleID })
}

// releaseSlot hands freed slots to the waiting runs and publishes the new state.
func (r *Runner) releaseSlot() {
	r.fillSlots()
	r.pushRuntime()
}

// fillSlots fires waiting runs, oldest first, while slots are free; it reports whether any run stopped waiting.
func (r *Runner) fillSlots() bool {
	popped := false
	for {
		r.mu.Lock()
		if len(r.waiting) == 0 || len(r.inflight) >= r.maxRunsLocked() {
			r.mu.Unlock()
			return popped
		}
		id := r.waiting[0]
		r.waiting = r.waiting[1:]
		r.mu.Unlock()
		popped = true
		r.fire(id)
	}
}

// deferRun records that a due run was deferred for reason and schedules its retry with exponential backoff (see protocol.ScheduleDeferDelay). It leaves no run record and does not count toward MaxRuns.
func (r *Runner) deferRun(scheduleID, reason string) {
	now := r.now()
	r.mu.Lock()
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok || sc.Paused || sc.Completed {
		r.mu.Unlock()
		return
	}
	d := protocol.ScheduleDeferral{Since: now}
	if sc.Deferred != nil {
		d = *sc.Deferred
	}
	d.Count++
	d.LastReason = reason
	d.RetryAt = now.Add(protocol.ScheduleDeferDelay(d.Count))
	sc.Deferred = &d
	saved, err := r.store.SaveSchedule(sc)
	if err == nil {
		r.deferred[scheduleID] = struct{}{}
		r.deferredDirty = true
		r.fillNextRunLocked(&saved)
	}
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
	r.pushRuntime()
}

// deferStarted defers a run that took a slot but found its session busy only at dispatch: its record is dropped and its slot released. The event that started it, if any, goes back to the queue (behind events that arrived meanwhile), since the run never reached its session.
func (r *Runner) deferStarted(scheduleID string, run protocol.ScheduleRun, reason string) {
	_ = r.store.DeleteScheduleRun(run.ID)
	if run.Trigger != nil {
		_, _ = r.store.EnqueueScheduleTrigger(scheduleID, *run.Trigger, maxQueuedTriggers+1)
	}
	r.reportRunActivity(run.ID, false)
	r.mu.Lock()
	delete(r.inflight, scheduleID)
	r.mu.Unlock()
	r.deferRun(scheduleID, reason)
	r.releaseSlot()
}

// clearDeferral ends a schedule's deferral once a run reached its session.
func (r *Runner) clearDeferral(scheduleID string) {
	r.mu.Lock()
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok || sc.Deferred == nil {
		r.mu.Unlock()
		return
	}
	sc.Deferred = nil
	saved, err := r.store.SaveSchedule(sc)
	if err == nil {
		if _, had := r.deferred[scheduleID]; had {
			delete(r.deferred, scheduleID)
			r.deferredDirty = true
		}
		r.fillNextRunLocked(&saved)
	}
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
	r.pushRuntime()
}

// Runtime returns the live run state: runs holding slots, runs waiting for one and deferred schedules.
func (r *Runner) Runtime() protocol.ScheduleRuntimeSnapshot {
	r.mu.Lock()
	snap := protocol.ScheduleRuntimeSnapshot{
		SlotsInUse:        len(r.inflight),
		MaxConcurrentRuns: r.maxRunsLocked(),
		Waiting:           slices.Clone(r.waiting),
	}
	if len(r.inflight) > 0 {
		snap.InFlight = make([]protocol.ScheduleInFlightRun, 0, len(r.inflight))
		for id, f := range r.inflight {
			snap.InFlight = append(snap.InFlight, protocol.ScheduleInFlightRun{ScheduleID: id, RunID: f.runID, SessionID: f.sessionID, Phase: f.phase, StartedAt: f.startedAt})
		}
	}
	if len(r.deferred) > 0 {
		if r.deferredDirty {
			if cap(r.deferredSorted) < len(r.deferred) {
				r.deferredSorted = make([]string, 0, len(r.deferred))
			} else {
				r.deferredSorted = r.deferredSorted[:0]
			}
			for id := range r.deferred {
				r.deferredSorted = append(r.deferredSorted, id)
			}
			if len(r.deferredSorted) > 1 {
				slices.Sort(r.deferredSorted)
			}
			r.deferredDirty = false
		}
		snap.Deferred = slices.Clone(r.deferredSorted)
	}
	r.mu.Unlock()
	if len(snap.InFlight) > 1 {
		slices.SortFunc(snap.InFlight, func(a, b protocol.ScheduleInFlightRun) int {
			if c := a.StartedAt.Compare(b.StartedAt); c != 0 {
				return c
			}
			return strings.Compare(a.ScheduleID, b.ScheduleID)
		})
	}
	return snap
}

func (r *Runner) pushRuntime() {
	r.mu.Lock()
	fn := r.onRuntime
	r.mu.Unlock()
	if fn != nil {
		fn(r.Runtime())
	}
}

// reconcile is the cronwake tick: it runs each cadence fire missed while the host slept once, re-arms the cron after a sleep, completes schedules whose expiry passed meanwhile, retries deferred runs that are due, starts one-time runs whose time passed while the daemon was off and lets waiting runs take slots a raised cap freed.
func (r *Runner) reconcile(now time.Time, slept bool) {
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	missed := cronwake.Reconcile(r.cron, r.entries, now, slept)
	r.nextValid = false
	r.mu.Unlock()
	for _, job := range missed {
		job.Run()
	}
	list, err := r.store.ListSchedules()
	if err != nil {
		return
	}
	r.mu.Lock()
	clear(r.deferred)
	for _, sc := range list {
		if sc.Deferred != nil && !sc.Paused && !sc.Completed {
			r.deferred[sc.ID] = struct{}{}
		}
	}
	r.deferredDirty = true
	r.mu.Unlock()
	for _, sc := range list {
		switch {
		case sc.Paused || sc.Completed:
		case r.shouldComplete(sc):
			r.complete(sc.ID)
		case sc.Deferred != nil && !now.Before(sc.Deferred.RetryAt):
			r.fire(sc.ID)
		case sc.At != nil && sc.Deferred == nil && now.Sub(*sc.At) > cronwake.Tick:
			// Its time passed while the daemon was off. A run that is going on or waits for a slot is not started twice.
			r.fire(sc.ID)
		}
	}
	if r.fillSlots() {
		r.pushRuntime()
	}
}
