//go:build !js

package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm-ai/kaji/packages/daemon/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceOps lets the runner create and archive the per-run workspaces used by isolated schedules, and gives pre-run gates their workspace environment.
type WorkspaceOps interface {
	CreateRunWorkspace(ctx context.Context, sc protocol.Schedule) (protocol.Workspace, error)
	ArchiveWorkspace(ctx context.Context, workspaceID string) error
	ProcessEnv(workspaceID, cwd string) map[string]string
	// RedactOutput masks the workspace's secrets, which ProcessEnv injects, in a pre-run gate's output before it is stored or shown.
	RedactOutput(workspaceID, text string) string
}

// ErrScheduleCompleted is returned when pausing, resuming or running a schedule that reached its end.
var ErrScheduleCompleted = errors.New("schedule is already completed")

// errTargetGone marks a run that can never succeed again (target session deleted/archived or cwd removed); the schedule is completed instead of retried.
type errTargetGone struct{ msg string }

func (e errTargetGone) Error() string { return e.msg }

// PRTriggers watches the pull or merge request of each schedule with a PR trigger and calls Runner.Trigger when it changes in the chosen way (prwatch.Triggers). Set is idempotent for an unchanged trigger.
type PRTriggers interface {
	Set(scheduleID, url, change string)
	Remove(scheduleID string)
}

// ErrTriggerQueueFull is returned when a schedule already holds the most events that may wait for its run.
var ErrTriggerQueueFull = errors.New("too many events are waiting for this schedule")

// Runner executes cron or interval scheduled sessions (new sessions or heartbeats into an existing session) and records run history.
type Runner struct {
	mu           sync.Mutex
	store        *store.Store
	sessions     *session.Manager
	cron         *cron.Cron
	entries      map[string]cron.EntryID
	nextByID     map[cron.EntryID]time.Time
	nextBySched  map[string]time.Time
	nextEarliest time.Time
	nextSnapWall time.Time
	nextValid    bool
	expiry       map[string]*time.Timer
	// inflight holds the run of each schedule that has one; every in-flight run holds one of the run slots (see runner_slots.go).
	inflight map[string]*inflightRun
	// waiting lists the schedules whose due run waits for a free slot, in the order they came due.
	waiting []string
	// userInput records when someone last sent each session a message, so a heartbeat does not cut into a conversation.
	userInput          map[string]time.Time
	lastUserInputPrune time.Time
	// deferred tracks active schedules with a non-nil Deferred state so Runtime() avoids scanning SQLite.
	deferred       map[string]struct{}
	deferredSorted []string
	deferredDirty  bool
	// limits reads the daemon's schedules settings; nil uses the defaults.
	limits func() protocol.SchedulesConfig
	// onRuntime hears every change of the run slots, waiting runs and deferrals.
	onRuntime func(protocol.ScheduleRuntimeSnapshot)
	onUpdate  func(protocol.Schedule)
	ws        WorkspaceOps
	// notifiable reports whether a session of providerID (sessionID "" for one about to be created) can call schedule_notify; nil assumes it can.
	notifiable func(providerID, sessionID string) bool
	// onRunActivity hears a run start (true) and settle (false), so the daemon can keep its host awake meanwhile.
	onRunActivity func(runID string, active bool)
	// prTriggers polls the change requests of schedules with a PR trigger; nil until SetPRTriggers.
	prTriggers PRTriggers
	// botChat routes bot-owned schedules (sc.BotID != "") through the bot service so SOUL.md, MEMORY.md, and bot MCP tools apply.
	botChat func(ctx context.Context, botID, prompt, source string) (string, error)
	// restartHold defers due runs and refuses manual ones while the daemon settles for a restart.
	restartHold bool
	// resumed holds the runs of the previous daemon whose session's turn goes on, until ResumeRuns waits for them.
	resumed []resumedRun

	ctx    context.Context
	cancel context.CancelFunc
	now    func() time.Time
}

type resumedRun struct {
	sc  protocol.Schedule
	run protocol.ScheduleRun
}

func NewRunner(st *store.Store, am *session.Manager, onUpdate func(protocol.Schedule)) (*Runner, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		store:       st,
		sessions:    am,
		cron:        cron.New(),
		entries:     make(map[string]cron.EntryID),
		nextByID:    make(map[cron.EntryID]time.Time),
		nextBySched: make(map[string]time.Time),
		expiry:      make(map[string]*time.Timer),
		inflight:    make(map[string]*inflightRun),
		userInput:   make(map[string]time.Time),
		deferred:    make(map[string]struct{}),
		onUpdate:    onUpdate,
		ctx:         ctx,
		cancel:      cancel,
		now:         func() time.Time { return time.Now().UTC() },
	}
	list, err := st.ListSchedules()
	if err != nil {
		cancel()
		return nil, err
	}
	r.mu.Lock()
	for _, sc := range list {
		sc = r.recoverLocked(sc)
		if sc.Paused || sc.Completed {
			continue
		}
		if sc.Deferred != nil {
			r.deferred[sc.ID] = struct{}{}
			r.deferredDirty = true
		}
		_ = r.registerLocked(sc)
	}
	r.mu.Unlock()
	r.cron.Start()
	go cronwake.Watch(ctx, r.reconcile)
	return r, nil
}

// ResumeRuns waits again for the turns that outlived the previous daemon. Call it once, when the runner's callbacks are set.
func (r *Runner) ResumeRuns() {
	r.mu.Lock()
	resumed := r.resumed
	r.resumed = nil
	ops := r.ws
	r.mu.Unlock()
	for _, s := range resumed {
		r.reportRunActivity(s.run.ID, true)
		go r.await(s.sc, s.run, ops)
	}
}

// SetRunActivity sets the callback that hears each run start and settle.
func (r *Runner) SetRunActivity(fn func(runID string, active bool)) {
	r.mu.Lock()
	r.onRunActivity = fn
	r.mu.Unlock()
}

func (r *Runner) reportRunActivity(runID string, active bool) {
	r.mu.Lock()
	fn := r.onRunActivity
	r.mu.Unlock()
	if fn != nil {
		fn(runID, active)
	}
}

// SetRestartHold switches the restart hold: while it holds, due runs are deferred (and retried with the deferral backoff, by this daemon or the next) and manual runs are refused. Runs in flight are not touched.
func (r *Runner) SetRestartHold(hold bool) {
	r.mu.Lock()
	r.restartHold = hold
	r.mu.Unlock()
}

// SetWorkspaceOps wires workspace creation/archival for schedules with Isolation set.
func (r *Runner) SetWorkspaceOps(ops WorkspaceOps) {
	r.mu.Lock()
	r.ws = ops
	r.mu.Unlock()
}

// SetNotifyAvailable wires the check that a run's session receives the schedule_notify tool. A silent schedule whose session cannot call it runs as a normal, notifying round, because a silent run with no way to alert would hide every result from the user.
func (r *Runner) SetNotifyAvailable(fn func(providerID, sessionID string) bool) {
	r.mu.Lock()
	r.notifiable = fn
	r.mu.Unlock()
}

// SetBotChat installs the callback that dispatches bot-owned schedules (sc.BotID != "")
// through the bot's home session so its SOUL.md, MEMORY.md, and bot MCP tools apply.
func (r *Runner) SetBotChat(fn func(ctx context.Context, botID, prompt, source string) (string, error)) {
	r.mu.Lock()
	r.botChat = fn
	r.mu.Unlock()
}

// silentIfNotifiable clears sc.Silent for this run when its session cannot call schedule_notify, so the run neither carries the silent instruction nor suppresses its finish notification.
func silentIfNotifiable(sc protocol.Schedule, notifiable func(providerID, sessionID string) bool, sessions *session.Manager) protocol.Schedule {
	if !sc.Silent || notifiable == nil {
		return sc
	}
	providerID, sessionID := sc.Provider, ""
	if providerID == "" && sc.ProfileID != "" {
		if p, err := sessions.Profile(sc.ProfileID); err == nil {
			providerID = p.Provider
		}
	}
	if sc.TargetsSession() {
		snap, ok := sessions.Get(sc.TargetSessionID)
		if !ok {
			// Dispatch fails the run as target-gone; nothing is suppressed.
			return sc
		}
		providerID, sessionID = snap.Provider, snap.ID
	}
	if !notifiable(providerID, sessionID) {
		sc.Silent = false
	}
	return sc
}

func (r *Runner) Close() {
	r.cancel()
	r.mu.Lock()
	ctx := r.cron.Stop()
	for id, t := range r.expiry {
		t.Stop()
		delete(r.expiry, id)
	}
	r.mu.Unlock()
	<-ctx.Done()
}

// recoverLocked keeps the runs whose session's turn outlived the previous daemon (see ResumeRuns), marks the others it left running as interrupted and completes schedules whose target or limits are gone.
func (r *Runner) recoverLocked(sc protocol.Schedule) protocol.Schedule {
	// A run that may have done its work is not started a second time.
	interruptedOnce := false
	if runs, err := r.store.ListScheduleRuns(sc.ID, 20); err == nil {
		for _, run := range runs {
			if run.Status != protocol.ScheduleRunRunning {
				continue
			}
			// The session manager settled every turn that ended with the previous daemon, so a running session is still at this run's turn.
			if ag, ok := r.sessions.Get(run.SessionID); ok && ag.Status == protocol.SessionStatusRunning && r.inflight[sc.ID] == nil {
				r.inflight[sc.ID] = &inflightRun{runID: run.ID, sessionID: run.SessionID, phase: protocol.ScheduleRunPhaseRunning, startedAt: run.StartedAt}
				resumed := sc
				resumed.Silent = run.Silent
				r.resumed = append(r.resumed, resumedRun{sc: resumed, run: run})
				continue
			}
			fin := r.now()
			run.Status = protocol.ScheduleRunInterrupted
			run.Error = "The daemon stopped before the scheduled run finished"
			run.FinishedAt = &fin
			_ = r.store.SaveScheduleRun(run)
			interruptedOnce = interruptedOnce || r.ranOnce(sc, run)
			if run.Silent && run.SessionID != "" {
				_, _ = r.sessions.EndSilentRun(run.SessionID, run.ID, false)
			}
		}
	}
	if sc.Completed {
		return sc
	}
	complete := interruptedOnce || r.shouldComplete(sc)
	if sc.TargetsSession() {
		if snap, ok := r.sessions.Get(sc.TargetSessionID); ok && snap.Archived || r.sessions.Gone(sc.TargetSessionID) {
			complete = true
		}
	}
	if !complete {
		return sc
	}
	sc.Completed = true
	if saved, err := r.store.SaveSchedule(sc); err == nil {
		return saved
	}
	return sc
}

func (r *Runner) ensureNextRunsLocked() {
	if len(r.entries) == 0 {
		return
	}
	if r.nextValid && !r.nextEarliest.IsZero() {
		now := time.Now()
		if now.Before(r.nextEarliest) && !now.Round(0).Before(r.nextSnapWall) {
			return
		}
	}
	all := r.cron.Entries()
	if r.nextByID == nil {
		r.nextByID = make(map[cron.EntryID]time.Time, len(all))
	} else {
		clear(r.nextByID)
	}
	var earliest time.Time
	hasZero := false
	for i := range all {
		next := all[i].Next
		if next.IsZero() {
			hasZero = true
			continue
		}
		r.nextByID[all[i].ID] = next
		if earliest.IsZero() || next.Before(earliest) {
			earliest = next
		}
	}
	if r.nextBySched == nil {
		r.nextBySched = make(map[string]time.Time, len(r.entries))
	} else {
		clear(r.nextBySched)
	}
	for id, eid := range r.entries {
		if next, ok := r.nextByID[eid]; ok {
			r.nextBySched[id] = next
		}
	}
	r.nextEarliest = earliest
	r.nextSnapWall = time.Now().Round(0)
	r.nextValid = !hasZero && !earliest.IsZero()
}

func (r *Runner) List() ([]protocol.Schedule, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.entries) == 0 {
		for i := range list {
			list[i].NextRunAt = nil
		}
		return list, nil
	}
	r.ensureNextRunsLocked()
	var nextTimes []time.Time
	for i := range list {
		list[i].NextRunAt = nil
		if next, hasNext := r.nextBySched[list[i].ID]; hasNext {
			if nextTimes == nil {
				nextTimes = make([]time.Time, len(list))
			}
			nextTimes[i] = next
			list[i].NextRunAt = &nextTimes[i]
		}
	}
	return list, nil
}

// Get returns a schedule by ID with its next run time.
func (r *Runner) Get(id string) (protocol.Schedule, error) {
	sc, ok, err := r.load(id)
	if err != nil {
		return sc, err
	}
	if !ok {
		return sc, fmt.Errorf("schedule %q not found", id)
	}
	r.mu.Lock()
	r.fillNextRunLocked(&sc)
	r.mu.Unlock()
	return sc, nil
}

func (r *Runner) fillNextRunLocked(sc *protocol.Schedule) {
	sc.NextRunAt = nil
	if eid, ok := r.entries[sc.ID]; ok {
		r.ensureNextRunsLocked()
		if next, hasNext := r.nextByID[eid]; hasNext {
			t := next
			sc.NextRunAt = &t
		}
	}
}

func (r *Runner) load(id string) (protocol.Schedule, bool, error) {
	return r.store.GetSchedule(id)
}

// validate normalizes user-editable fields and rejects invalid cadence, timezone, limits or targets. kept is the stored schedule, or the zero one for a new schedule: its target session and directory are not re-checked, so a schedule whose session was archived or whose directory is gone can still be paused, renamed or deleted.
func (r *Runner) validate(sc *protocol.Schedule, kept protocol.Schedule) error {
	sc.Prompt = strings.TrimSpace(sc.Prompt)
	sc.Name = strings.TrimSpace(sc.Name)
	sc.Cron = strings.TrimSpace(sc.Cron)
	sc.Timezone = strings.TrimSpace(sc.Timezone)
	sc.TargetSessionID = strings.TrimSpace(sc.TargetSessionID)
	sc.Until = strings.TrimSpace(sc.Until)
	sc.ProfileID = strings.TrimSpace(sc.ProfileID)
	if sc.Prompt == "" {
		return errors.New("schedule prompt is required")
	}
	if err := normalizeTriggers(sc); err != nil {
		return err
	}
	if sc.TimeLimitMinutes < 0 || sc.TimeLimitMinutes > protocol.MaxScheduleTimeLimitMinutes {
		return fmt.Errorf("the time limit of a run must be between 0 and %d minutes", protocol.MaxScheduleTimeLimitMinutes)
	}
	if sc.At != nil {
		if err := r.validateAt(sc, kept); err != nil {
			return err
		}
	} else if sc.EventOnly() {
		if !sc.HasTrigger() {
			return errors.New("schedule requires a time, a cron expression or an interval, or a webhook or pull request trigger")
		}
		sc.Cron, sc.EveryMs, sc.Timezone = "", 0, ""
	} else if _, err := scheduleSpec(*sc); err != nil {
		return err
	}
	if sc.MaxRuns < 0 {
		return errors.New("maxRuns must be a positive integer")
	}
	if sc.PreRun != nil {
		sc.PreRun.Command = strings.TrimSpace(sc.PreRun.Command)
		if sc.PreRun.TimeoutMs < 0 {
			return errors.New("pre-run timeout must not be negative")
		}
		if sc.PreRun.Command == "" {
			sc.PreRun = nil
		}
	}
	switch sc.Isolation {
	case protocol.ScheduleIsolationNone, protocol.ScheduleIsolationLocal, protocol.ScheduleIsolationWorktree:
	default:
		return fmt.Errorf("invalid isolation %q (expected local or worktree)", sc.Isolation)
	}
	// An existing session has its own setup. A profile that was deleted later does not keep the schedule from being edited; its runs say what is missing.
	if sc.TargetsSession() {
		sc.ProfileID = ""
	} else if sc.ProfileID == "" && sc.Provider == "" {
		// Whoever clears the profile gives a provider; an edit with neither comes from an app that does not know profiles.
		sc.ProfileID = kept.ProfileID
	} else if sc.ProfileID != "" && sc.ProfileID != kept.ProfileID {
		p, err := r.sessions.Profile(sc.ProfileID)
		if err != nil {
			return err
		}
		sc.ProfileID = p.ID
	}
	if sc.TargetsSession() {
		snap, ok := r.sessions.Get(sc.TargetSessionID)
		if sc.TargetSessionID != kept.TargetSessionID {
			if !ok {
				return fmt.Errorf("session %q not found", sc.TargetSessionID)
			}
			if snap.Archived {
				return fmt.Errorf("session %q is archived", sc.TargetSessionID)
			}
		}
		sc.IsHeartbeat = true
		if ok && sc.WorkspaceID == "" {
			sc.WorkspaceID = snap.WorkspaceID
		}
		if ok && sc.Cwd == "" {
			sc.Cwd = snap.Cwd
		}
	} else if sc.Cwd != kept.Cwd || kept.TargetsSession() {
		if err := checkRunCwd(sc.Cwd); err != nil {
			return fmt.Errorf("%s does not exist or is not a directory", sc.Cwd)
		}
	}
	return nil
}

// validateAt checks the time of a one-time schedule: a new time must be ahead, and one that passed while the schedule was paused does not run when it is resumed.
func (r *Runner) validateAt(sc *protocol.Schedule, kept protocol.Schedule) error {
	if sc.Cron != "" || sc.EveryMs > 0 || sc.HasTrigger() {
		return errors.New("a schedule that runs once at a time takes no cron expression, interval or trigger")
	}
	at := sc.At.UTC().Truncate(time.Second)
	sc.At, sc.Timezone = &at, ""
	if at.After(r.now()) || movedAt(*sc, kept) == nil && (sc.Paused || !kept.Paused) {
		return nil
	}
	return errors.New("the time of the run has passed; choose a later one")
}

// movedAt is the time sc runs at once when that is another one than kept's.
func movedAt(sc, kept protocol.Schedule) *time.Time {
	if sc.At == nil || kept.At != nil && kept.At.Equal(*sc.At) {
		return nil
	}
	return sc.At
}

// onceAt fires at one time. The runner's reconcile starts a run whose time passed while the daemon was off.
type onceAt time.Time

func (o onceAt) Next(t time.Time) time.Time {
	if at := time.Time(o); at.After(t) {
		return at
	}
	return time.Time{}
}

// ranOnce reports whether run was the one of a one-time schedule, which it completes whatever its outcome. The user may have chosen another time meanwhile.
func (r *Runner) ranOnce(sc protocol.Schedule, run protocol.ScheduleRun) bool {
	return sc.At != nil && !run.Manual && !sc.At.After(r.now())
}

// anchoredEvery fires every interval on a grid anchored at a fixed time, so the phase survives daemon restarts (robfig's cron.Every restarts the interval from the moment it is registered, which starves long intervals on a daemon that restarts more often than the interval).
type anchoredEvery struct {
	anchor time.Time
	every  time.Duration
}

// Next returns the first grid point strictly after t; the first run is one interval after the anchor.
func (s anchoredEvery) Next(t time.Time) time.Time {
	if t.Before(s.anchor) {
		return s.anchor.Add(s.every)
	}
	n := t.Sub(s.anchor)/s.every + 1
	return s.anchor.Add(n * s.every)
}

type cronSpecKey struct {
	expr string
	tz   string
}

var (
	tzCache       sync.Map // string -> *time.Location
	cronCacheMu   sync.RWMutex
	cronSpecCache = make(map[cronSpecKey]cron.Schedule)
)

const maxCronSpecCacheEntries = 2048

func loadLocationCached(tz string) (*time.Location, error) {
	if v, ok := tzCache.Load(tz); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, err
	}
	tzCache.Store(tz, loc)
	return loc, nil
}

// scheduleSpec resolves the cadence into a robfig schedule: a fixed interval for EveryMs, else Cron evaluated in Timezone. A monthly cron on one fixed day ("M H D * *") runs on the last day of months shorter than D instead of skipping them.
func scheduleSpec(sc protocol.Schedule) (cron.Schedule, error) {
	if sc.At != nil {
		return onceAt(*sc.At), nil
	}
	if sc.EveryMs > 0 {
		if sc.Every() < time.Second {
			return nil, errors.New("interval must be at least 1s")
		}
		anchor := sc.CreatedAt
		if anchor.IsZero() {
			anchor = time.Now()
		}
		return anchoredEvery{anchor: anchor, every: sc.Every().Truncate(time.Second)}, nil
	}
	cronExpr := strings.TrimSpace(sc.Cron)
	if cronExpr == "" {
		return nil, errors.New("schedule requires a cron expression or an interval")
	}
	if strings.Contains(sc.Cron, "TZ=") {
		return nil, errors.New("set the timezone field instead of a CRON_TZ prefix")
	}
	tz := strings.TrimSpace(sc.Timezone)
	key := cronSpecKey{expr: sc.Cron, tz: tz}
	cronCacheMu.RLock()
	if cached, ok := cronSpecCache[key]; ok {
		cronCacheMu.RUnlock()
		return cached, nil
	}
	cronCacheMu.RUnlock()

	spec, loc := sc.Cron, time.Local
	if tz != "" {
		l, err := loadLocationCached(tz)
		if err != nil {
			return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
		}
		spec, loc = "CRON_TZ="+tz+" "+spec, l
	}
	parsed, err := cron.ParseStandard(spec)
	if err != nil {
		return nil, fmt.Errorf("invalid cron expression %q: %w", sc.Cron, err)
	}
	var result cron.Schedule = parsed
	if monthly, ok := protocol.ParseMonthlyCron(sc.Cron, loc); ok {
		result = monthly
	}
	cronCacheMu.Lock()
	if len(cronSpecCache) >= maxCronSpecCacheEntries {
		clear(cronSpecCache)
	}
	cronSpecCache[key] = result
	cronCacheMu.Unlock()
	return result, nil
}

func (r *Runner) Create(sc protocol.Schedule) (protocol.Schedule, error) {
	if sc.ID == "" {
		sc.ID = "sched-" + uuid.NewString()[:8]
	}
	if err := r.validate(&sc, protocol.Schedule{}); err != nil {
		return sc, err
	}
	if sc.ExpiresAt != nil && !sc.ExpiresAt.After(r.now()) {
		return sc, errors.New("expiresAt must be in the future")
	}
	sc.RunCount = 0
	sc.Completed = false
	sc.Deferred = nil
	sc.LastRunAt = nil
	sc.LastStatus = ""
	sc.NextRunAt = nil
	r.mu.Lock()
	if err := r.syncEndpointLocked(&sc, nil); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return sc, err
	}
	if !saved.Paused {
		_ = r.registerLocked(saved)
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	return saved, nil
}

// Update replaces the user-editable fields of a schedule; run bookkeeping (RunCount, LastRun*, Completed, Deferred) stays daemon-owned. A schedule that ended because its session or directory was gone starts again when it gets another one, or once the directory is back, unless it also reached its limits. Pausing drops a deferred or waiting run.
func (r *Runner) Update(sc protocol.Schedule) (protocol.Schedule, error) {
	r.mu.Lock()
	cur, ok, err := r.load(sc.ID)
	if err != nil || !ok {
		r.mu.Unlock()
		if err == nil {
			err = fmt.Errorf("schedule %q not found", sc.ID)
		}
		return sc, err
	}
	if err := r.validate(&sc, cur); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	sc.CreatedAt = cur.CreatedAt
	sc.RunCount = cur.RunCount
	sc.LastRunAt = cur.LastRunAt
	sc.LastStatus = cur.LastStatus
	retargeted := sc.TargetSessionID != cur.TargetSessionID || !sc.TargetsSession() && sc.Cwd != cur.Cwd
	// A one-time schedule that ran is armed again by another time or a cadence.
	rearmed := movedAt(sc, cur) != nil || cur.At != nil && sc.At == nil
	sc.Completed = cur.Completed && (!retargeted && !rearmed && !r.directoryBack(cur) || r.shouldComplete(sc))
	if sc.Completed && cur.Paused != sc.Paused {
		r.mu.Unlock()
		return cur, ErrScheduleCompleted
	}
	sc.Deferred = cur.Deferred
	idle := sc.Paused || sc.Completed
	if idle {
		sc.Deferred = nil
	}
	sc.NextRunAt = nil
	if err := r.syncEndpointLocked(&sc, &cur); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return sc, err
	}
	r.unregisterCadenceLocked(saved.ID)
	if !idle {
		if saved.Deferred != nil {
			r.deferred[saved.ID] = struct{}{}
			r.deferredDirty = true
		} else {
			if _, had := r.deferred[saved.ID]; had {
				delete(r.deferred, saved.ID)
				r.deferredDirty = true
			}
		}
		_ = r.registerLocked(saved)
	} else {
		if _, had := r.deferred[saved.ID]; had {
			delete(r.deferred, saved.ID)
			r.deferredDirty = true
		}
		r.removePRTriggerLocked(saved.ID)
		r.dropWaitingLocked(saved.ID)
		// A paused schedule takes no events, and the ones that waited for it are dropped rather than run on resume.
		_ = r.store.ClearScheduleTriggers(saved.ID)
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	if idle && cur.Deferred != nil {
		r.pushRuntime()
	}
	if !idle {
		go r.drain(saved.ID)
	}
	return saved, nil
}

// syncEndpointLocked keeps the schedule's webhook endpoint in step with its trigger: a new trigger gets an endpoint with a generated id and secret, an edited one keeps its endpoint and dispatch count (reset when the schedule is resumed), and a removed one loses it. cur is the stored schedule, nil on create.
func (r *Runner) syncEndpointLocked(sc *protocol.Schedule, cur *protocol.Schedule) error {
	if sc.Webhook == nil {
		if cur != nil && cur.Webhook != nil {
			return r.store.DeleteWebhookEndpoint(protocol.WebhookTargetSchedule, sc.ID)
		}
		return nil
	}
	ep, err := r.store.EnsureWebhookEndpoint(protocol.WebhookTargetSchedule, sc.ID, sc.Webhook.Preset)
	if err != nil {
		return err
	}
	sc.Webhook.EndpointID = ep.ID
	sc.Webhook.Dispatched = 0
	if cur != nil && cur.Webhook != nil && !(cur.Paused && !sc.Paused) {
		sc.Webhook.Dispatched = cur.Webhook.Dispatched
	}
	return nil
}

// SetPaused pauses or resumes a schedule; completed schedules cannot change state.
func (r *Runner) SetPaused(id string, paused bool) (protocol.Schedule, error) {
	sc, err := r.Get(id)
	if err != nil {
		return sc, err
	}
	if sc.Completed {
		return sc, ErrScheduleCompleted
	}
	if sc.Paused == paused {
		return sc, nil
	}
	sc.Paused = paused
	return r.Update(sc)
}

func (r *Runner) Delete(id string) error {
	r.mu.Lock()
	r.unregisterLocked(id)
	r.dropWaitingLocked(id)
	if _, had := r.deferred[id]; had {
		delete(r.deferred, id)
		r.deferredDirty = true
	}
	_ = r.store.ClearScheduleTriggers(id)
	_ = r.store.DeleteWebhookEndpoint(protocol.WebhookTargetSchedule, id)
	r.mu.Unlock()
	err := r.store.DeleteSchedule(id)
	r.pushRuntime()
	return err
}

func (r *Runner) Logs(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	if _, ok, err := r.load(scheduleID); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("schedule %q not found", scheduleID)
	}
	return r.store.ListScheduleRuns(scheduleID, limit)
}

// RunOnce triggers an immediate manual run; it does not move the cadence or complete the schedule. A manual run is not deferred or queued: it fails at once when its session is busy or every run slot is taken.
func (r *Runner) RunOnce(scheduleID string) (protocol.ScheduleRun, error) {
	sc, ok, err := r.load(scheduleID)
	if err != nil {
		return protocol.ScheduleRun{}, err
	}
	if !ok {
		return protocol.ScheduleRun{}, fmt.Errorf("schedule %q not found", scheduleID)
	}
	if sc.Completed {
		return protocol.ScheduleRun{}, ErrScheduleCompleted
	}
	return r.start(sc, true, false)
}

// TriggerWebhook offers a verified webhook delivery to the schedule its endpoint dispatches to and returns the protocol.WebhookResult* outcome: deliveries for a schedule without a webhook trigger, or one that is paused or completed, are ignored, and events outside its filters are filtered.
func (r *Runner) TriggerWebhook(scheduleID string, ev protocol.ScheduleRunTrigger) (string, error) {
	sc, ok, err := r.load(scheduleID)
	if err != nil {
		return "", err
	}
	if !ok || sc.Webhook == nil {
		return protocol.WebhookResultIgnored, nil
	}
	if !protocol.WebhookEventMatches(sc.Webhook.Events, ev.Event, ev.Action) {
		return protocol.WebhookResultFiltered, nil
	}
	queued, err := r.Trigger(scheduleID, ev)
	if err != nil {
		return "", err
	}
	if !queued {
		return protocol.WebhookResultIgnored, nil
	}
	return protocol.WebhookResultQueued, nil
}

// PreviewWebhook returns what TriggerWebhook would do with a delivery, without doing it.
func (r *Runner) PreviewWebhook(scheduleID string, ev protocol.ScheduleRunTrigger) (string, error) {
	sc, ok, err := r.load(scheduleID)
	switch {
	case err != nil:
		return "", err
	case !ok || sc.Webhook == nil:
		return protocol.WebhookResultIgnored, nil
	case !protocol.WebhookEventMatches(sc.Webhook.Events, ev.Event, ev.Action):
		return protocol.WebhookResultFiltered, nil
	case sc.Paused || sc.Completed:
		return protocol.WebhookResultIgnored, nil
	}
	return protocol.WebhookResultQueued, nil
}

// Trigger queues an event-started run. Events wait in a durable per-schedule queue while a run is in flight, while every run slot is taken or while a heartbeat target is busy, and start one run each, in order; a queued event survives a daemon restart until its run starts, and a started run is never replayed, because the daemon cannot prove it had no side effects. It reports false for a schedule that is gone, paused or completed.
func (r *Runner) Trigger(scheduleID string, ev protocol.ScheduleRunTrigger) (bool, error) {
	r.mu.Lock()
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok || sc.Paused || sc.Completed {
		r.mu.Unlock()
		return false, err
	}
	queued, err := r.store.EnqueueScheduleTrigger(scheduleID, ev, maxQueuedTriggers)
	r.mu.Unlock()
	if err != nil {
		return false, err
	}
	if !queued {
		return false, ErrTriggerQueueFull
	}
	// Starting the session (a worktree, setup scripts) can outlast a sender's delivery timeout, so the run starts in the background and the caller answers at once.
	go r.drain(scheduleID)
	return true, nil
}

// ResumeQueuedTriggers starts the runs of events that were queued when the daemon stopped; call it once the runner's dependencies are wired.
func (r *Runner) ResumeQueuedTriggers() {
	ids, err := r.store.QueuedTriggerSchedules()
	if err != nil {
		return
	}
	for _, id := range ids {
		go r.drain(id)
	}
}

// drain starts the run of the schedule's oldest queued event unless a run is in flight; finish calls it again for the next one. The run goes through fire, so it takes a run slot (waiting for one past the concurrency cap) and is deferred while its heartbeat session is busy; the event stays queued until its run holds a slot.
func (r *Runner) drain(scheduleID string) {
	if r.ctx.Err() != nil {
		return
	}
	r.mu.Lock()
	busy := r.inflight[scheduleID] != nil
	r.mu.Unlock()
	if busy {
		return
	}
	if has, err := r.store.HasScheduleTriggers(scheduleID); err != nil || !has {
		return
	}
	r.fire(scheduleID)
}

// takeTrigger pops the schedule's oldest queued event for a run that holds its slot. A webhook run that reaches the trigger's MaxRuns pauses the schedule (the circuit breaker) and drops what is still queued.
func (r *Runner) takeTrigger(scheduleID string) (*protocol.ScheduleRunTrigger, bool) {
	r.mu.Lock()
	ev, ok, err := r.store.PopScheduleTrigger(scheduleID)
	if err != nil || !ok {
		r.mu.Unlock()
		return nil, false
	}
	var changed *protocol.Schedule
	if sc, found, err := r.load(scheduleID); err == nil && found && ev.Source == protocol.ScheduleTriggerWebhook && sc.Webhook != nil {
		sc.Webhook.Dispatched++
		if sc.Webhook.MaxRuns > 0 && sc.Webhook.Dispatched >= sc.Webhook.MaxRuns {
			sc.Paused = true
			sc.Deferred = nil
			if _, had := r.deferred[sc.ID]; had {
				delete(r.deferred, sc.ID)
				r.deferredDirty = true
			}
			r.unregisterLocked(sc.ID)
			r.dropWaitingLocked(sc.ID)
			_ = r.store.ClearScheduleTriggers(sc.ID)
		}
		if saved, err := r.store.SaveSchedule(sc); err == nil {
			r.fillNextRunLocked(&saved)
			changed = &saved
		}
	}
	r.mu.Unlock()
	if changed != nil {
		r.notify(*changed)
	}
	return &ev, true
}

// fire is the cadence callback, also used for deferral retries, runs that waited for a slot and queued events: it skips paused/completed schedules and overlapping runs, completes schedules past their limits, defers runs whose session is busy and queues runs past the concurrency cap. A schedule with queued events runs the oldest one, whatever brought it due.
func (r *Runner) fire(id string) {
	r.mu.Lock()
	r.nextValid = false
	r.mu.Unlock()
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Paused || sc.Completed {
		return
	}
	if r.shouldComplete(sc) {
		r.complete(id)
		return
	}
	_, _ = r.start(sc, false, true)
}

func (r *Runner) shouldComplete(sc protocol.Schedule) bool {
	if sc.ExpiresAt != nil && !r.now().Before(*sc.ExpiresAt) {
		return true
	}
	return sc.MaxRuns > 0 && sc.RunCount >= sc.MaxRuns
}

// directoryBack reports whether a completed schedule ended because its directory was gone, which exists again.
func (r *Runner) directoryBack(sc protocol.Schedule) bool {
	runs, err := r.store.ListScheduleRuns(sc.ID, 1)
	return err == nil && len(runs) == 1 && !sc.TargetsSession() && runs[0].Error == errCwdGone(sc.Cwd).Error() && checkRunCwd(sc.Cwd) == nil
}

// complete marks a schedule terminal and removes it from the cadence.
func (r *Runner) complete(id string) {
	r.mu.Lock()
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Completed {
		r.mu.Unlock()
		return
	}
	sc.Completed = true
	sc.Deferred = nil
	if _, had := r.deferred[id]; had {
		delete(r.deferred, id)
		r.deferredDirty = true
	}
	r.unregisterLocked(id)
	r.dropWaitingLocked(id)
	_ = r.store.ClearScheduleTriggers(id)
	saved, err := r.store.SaveSchedule(sc)
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
	r.pushRuntime()
}

// registerLocked arms an active schedule: its cadence (none for an event-only schedule), its expiry, and its PR trigger.
func (r *Runner) registerLocked(sc protocol.Schedule) error {
	id := sc.ID
	if sc.PRTrigger != nil && r.prTriggers != nil {
		r.prTriggers.Set(id, sc.PRTrigger.URL, sc.PRTrigger.Change)
	} else {
		r.removePRTriggerLocked(id)
	}
	if !sc.EventOnly() {
		spec, err := scheduleSpec(sc)
		if err != nil {
			return err
		}
		r.entries[id] = r.cron.Schedule(spec, cron.FuncJob(func() { r.fire(id) }))
		r.nextValid = false
	}
	if sc.ExpiresAt != nil {
		r.expiry[id] = time.AfterFunc(time.Until(*sc.ExpiresAt), func() {
			if cur, ok, err := r.load(id); err == nil && ok && r.shouldComplete(cur) {
				r.complete(id)
			}
		})
	}
	return nil
}

// unregisterLocked disarms a schedule that is paused, completed or deleted.
func (r *Runner) unregisterLocked(id string) {
	r.unregisterCadenceLocked(id)
	r.removePRTriggerLocked(id)
}

func (r *Runner) removePRTriggerLocked(id string) {
	if r.prTriggers != nil {
		r.prTriggers.Remove(id)
	}
}

// unregisterCadenceLocked removes the schedule's cron entry and expiry timer.
func (r *Runner) unregisterCadenceLocked(id string) {
	if eid, ok := r.entries[id]; ok {
		r.cron.Remove(eid)
		delete(r.entries, id)
		r.nextValid = false
	}
	if t, ok := r.expiry[id]; ok {
		t.Stop()
		delete(r.expiry, id)
	}
}

// buildFireBody mirrors Paseo's heartbeat prompt: a heading identifying the schedule run followed by the prompt.
func buildFireBody(sc protocol.Schedule, run protocol.ScheduleRun) string {
	heading := fmt.Sprintf("Schedule fired (id=%s, run=%s).", sc.ID, run.ID)
	if sc.Name != "" {
		heading = fmt.Sprintf("Schedule %q fired (id=%s, run=%s).", sc.Name, sc.ID, run.ID)
	}
	return heading + "\n" + runPrompt(sc, run)
}

// runPrompt is the prompt a run's session receives: the schedule's prompt, the framed event that started the run (if a trigger did), and the silent-run instruction.
func runPrompt(sc protocol.Schedule, run protocol.ScheduleRun) string {
	prompt := sc.Prompt
	if run.Trigger != nil {
		prompt += "\n\n" + FrameTrigger(*run.Trigger)
	}
	return withSilentInstruction(sc, prompt+untilInstruction(sc))
}

// silentRunInstruction is the per-run suffix of a silent schedule's prompt (Cindy's buildSilentRunInstruction): the session learns that a successful run stays quiet and how to ask for the user.
const silentRunInstruction = "\n\n---\n[Silent scheduled run]\nSuccessful runs do not notify the user. Your progress and results stay visible in this chat. If this run needs the user's attention, call the Kaji `schedule_notify` tool with a short message saying what they should look at."

func withSilentInstruction(sc protocol.Schedule, prompt string) string {
	if !sc.Silent {
		return prompt
	}
	return prompt + silentRunInstruction
}

// checkRunCwd fails a run whose working directory was removed; such a schedule can never succeed again.
func checkRunCwd(cwd string) error {
	if cwd == "" {
		return nil
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return errCwdGone(cwd)
	}
	return nil
}

func errCwdGone(cwd string) errTargetGone {
	return errTargetGone{fmt.Sprintf("working directory %s no longer exists", cwd)}
}

// start takes a run slot, records a running run and launches it; the turn is awaited in the background and finish() settles the schedule. A scheduled run whose heartbeat session is busy is deferred, and one past the concurrency cap waits for a slot; both return a zero run and no error. With takeEvent the run takes the schedule's oldest queued event once it holds its slot, so a deferred or waiting run leaves the event queued; an event-only schedule with no queued event starts nothing.
func (r *Runner) start(sc protocol.Schedule, manual, takeEvent bool) (protocol.ScheduleRun, error) {
	// A schedule whose own run is in flight skips the overlapping fire: its session is busy with that run, which is no reason to defer another one.
	r.mu.Lock()
	overlapping := r.inflight[sc.ID] != nil
	r.mu.Unlock()
	if overlapping {
		return protocol.ScheduleRun{}, fmt.Errorf("schedule %q already has a running run", sc.ID)
	}
	if takeEvent && sc.EventOnly() {
		if has, err := r.store.HasScheduleTriggers(sc.ID); err != nil || !has {
			// Nothing to run: a deferral left behind would be retried on every reconcile tick.
			r.clearDeferral(sc.ID)
			return protocol.ScheduleRun{}, err
		}
	}
	r.mu.Lock()
	held := r.restartHold
	r.mu.Unlock()
	if held {
		if manual {
			return protocol.ScheduleRun{}, errors.New("the daemon is preparing to restart; run the schedule again once it is back")
		}
		r.deferRun(sc.ID, protocol.ScheduleDeferDaemonRestart)
		return protocol.ScheduleRun{}, nil
	}
	if reason := r.busyReason(sc, manual); reason != "" {
		if manual {
			return protocol.ScheduleRun{}, errBusy{sessionID: sc.TargetSessionID, reason: reason}
		}
		r.deferRun(sc.ID, reason)
		return protocol.ScheduleRun{}, nil
	}
	run := protocol.ScheduleRun{
		ID:         "run-" + uuid.NewString()[:8],
		ScheduleID: sc.ID,
		Status:     protocol.ScheduleRunRunning,
		StartedAt:  r.now(),
		Manual:     manual,
	}
	if taken, err := r.takeSlot(sc, run, manual); !taken {
		return protocol.ScheduleRun{}, err
	}
	if takeEvent {
		if ev, ok := r.takeTrigger(sc.ID); ok {
			run.Trigger = ev
		} else if sc.EventOnly() {
			r.mu.Lock()
			delete(r.inflight, sc.ID)
			r.mu.Unlock()
			r.releaseSlot()
			return protocol.ScheduleRun{}, nil
		}
	}
	r.mu.Lock()
	ops := r.ws
	notifiable := r.notifiable
	r.mu.Unlock()
	if sc.Provider == "" && sc.ProfileID == "" {
		// A schedule saved without a provider or a profile runs the demo agent.
		sc.Provider = "demo"
	}
	sc = silentIfNotifiable(sc, notifiable, r.sessions)
	run.Silent = sc.Silent
	_ = r.store.SaveScheduleRun(run)
	r.reportRunActivity(run.ID, true)

	if sc.PreRun != nil {
		// The gate may take a while, so a gated run continues in the background and RunOnce returns it still running.
		go r.gate(sc, run, ops)
		return run, nil
	}
	return r.dispatch(sc, run, ops), nil
}

// dispatch starts the run's session (or prompts the heartbeat target) and awaits its turn in the background.
func (r *Runner) dispatch(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) protocol.ScheduleRun {
	r.mu.Lock()
	botChat := r.botChat
	r.mu.Unlock()
	var sessionID string
	var err error
	if sc.BotID != "" && botChat != nil {
		sessionID, err = botChat(r.ctx, sc.BotID, runPrompt(sc, run), "schedule:"+sc.ID)
	} else if sc.TargetsSession() {
		sessionID, err = r.promptTargetSession(sc, run)
	} else {
		sessionID, err = r.launchNewSession(sc, &run, ops)
	}
	if err != nil {
		if busy, ok := err.(errBusy); ok && !run.Manual {
			r.deferStarted(sc.ID, run, busy.reason)
			return run
		}
		_, gone := err.(errTargetGone)
		return r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", err.Error(), gone)
	}
	run.SessionID = sessionID
	_ = r.store.SaveScheduleRun(run)
	r.setWorking(sc.ID, sessionID)
	r.clearDeferral(sc.ID)

	go r.await(sc, run, ops)
	return run
}

// gate runs the schedule's pre-run command before any session starts, then dispatches, skips or fails the run on its decision. A skipped run starts nothing and notifies nobody. A failed gate alerts the user unless it looks transient, in which case it stays quiet until the outage has lasted a day, then alerts at most once a day.
func (r *Runner) gate(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) {
	if !sc.TargetsSession() {
		if err := checkRunCwd(sc.Cwd); err != nil {
			r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", err.Error(), true)
			return
		}
	}
	var env map[string]string
	if ops != nil {
		env = ops.ProcessEnv(sc.WorkspaceID, sc.Cwd)
	}
	res, reason := runPreRun(r.ctx, *sc.PreRun, protocol.ScheduleHookInput{
		ScheduleID: sc.ID,
		Name:       sc.Name,
		RunID:      run.ID,
		FiredAt:    run.StartedAt.Format(time.RFC3339Nano),
		WorkingDir: sc.Cwd,
		Trigger:    run.Trigger,
	}, sc.Cwd, env)
	if r.ctx.Err() != nil {
		// Daemon shutdown: the run stays "running" and is marked interrupted on the next start.
		return
	}
	if ops != nil {
		res.StdoutTail = ops.RedactOutput(sc.WorkspaceID, res.StdoutTail)
		res.StderrTail = ops.RedactOutput(sc.WorkspaceID, res.StderrTail)
		reason = ops.RedactOutput(sc.WorkspaceID, reason)
	}
	run.Hook = &res
	switch res.Decision {
	case protocol.ScheduleHookRun:
		_ = r.store.ClearScheduleHookOutage(sc.ID)
		_ = r.store.SaveScheduleRun(run)
		r.dispatch(sc, run, ops)
	case protocol.ScheduleHookSkip:
		_ = r.store.ClearScheduleHookOutage(sc.ID)
		r.finish(sc.ID, run, protocol.ScheduleRunSkipped, firstLine(res.StdoutTail), "", false)
	default:
		run.Notified = r.gateFailureAlerts(sc.ID, res.Transient)
		r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", reason, false)
		if run.Notified && sc.TargetsSession() {
			// A run without a session has nothing to raise attention on; a heartbeat's session carries the alert.
			_, _ = r.sessions.RaiseAttention(sc.TargetSessionID, protocol.AttentionError, reason)
		}
	}
}

// gateFailureAlerts tracks the schedule's transient gate outage and reports whether this failure alerts the user. A non-transient failure always alerts and ends the outage.
func (r *Runner) gateFailureAlerts(scheduleID string, transient bool) bool {
	if !transient {
		_ = r.store.ClearScheduleHookOutage(scheduleID)
		return true
	}
	now := r.now()
	outage, ok, err := r.store.ScheduleHookOutage(scheduleID)
	if err != nil {
		return true
	}
	if !ok {
		_ = r.store.SaveScheduleHookOutage(scheduleID, store.ScheduleHookOutage{FirstFailedAt: now})
		return false
	}
	if !shouldEscalateTransient(outage, now) {
		return false
	}
	outage.LastEscalatedAt = now
	_ = r.store.SaveScheduleHookOutage(scheduleID, outage)
	return true
}

// Notify is the schedule_notify tool: it flags the session's running scheduled run as alerted and raises attention on the session with message, so a silent round reaches the user.
func (r *Runner) Notify(sessionID, message string) (protocol.ScheduleRun, error) {
	snap, ok := r.sessions.Get(sessionID)
	if !ok {
		return protocol.ScheduleRun{}, fmt.Errorf("session %q not found", sessionID)
	}
	runID := snap.Labels[protocol.LabelScheduleRun]
	if runID == "" {
		return protocol.ScheduleRun{}, errors.New("this session was not started by a schedule")
	}
	r.mu.Lock()
	run, ok, err := r.store.GetScheduleRun(runID)
	if err == nil && (!ok || run.Status != protocol.ScheduleRunRunning) {
		err = fmt.Errorf("scheduled run %s is no longer running", runID)
	}
	if err == nil {
		run.Notified = true
		err = r.store.SaveScheduleRun(run)
	}
	r.mu.Unlock()
	if err != nil {
		return protocol.ScheduleRun{}, err
	}
	if _, err := r.sessions.RaiseAttention(sessionID, protocol.AttentionFinished, strings.TrimSpace(message)); err != nil {
		return run, err
	}
	return run, nil
}

// runLabels link a session to the run it serves; the silent label is set only while a silent round is in flight.
func runLabels(sc protocol.Schedule, runID string) map[string]string {
	labels := map[string]string{protocol.LabelScheduleID: sc.ID, protocol.LabelScheduleRun: runID}
	if sc.Silent {
		labels[protocol.LabelScheduleSilent] = runID
	}
	return labels
}

func (r *Runner) promptTargetSession(sc protocol.Schedule, run protocol.ScheduleRun) (string, error) {
	runID := run.ID
	snap, ok := r.sessions.Get(sc.TargetSessionID)
	if !ok && !r.sessions.Gone(sc.TargetSessionID) {
		return "", fmt.Errorf("the record of session %s cannot be read", sc.TargetSessionID)
	}
	if !ok {
		return "", errTargetGone{fmt.Sprintf("session %s no longer exists", sc.TargetSessionID)}
	}
	if snap.Archived || snap.Status == protocol.SessionStatusClosed {
		return "", errTargetGone{fmt.Sprintf("session %s is archived", sc.TargetSessionID)}
	}
	if reason := r.sessionBusy(snap); reason != "" {
		return "", errBusy{sessionID: snap.ID, reason: reason}
	}
	labels := runLabels(sc, runID)
	if !sc.Silent {
		// An empty value removes a silent label an earlier round of this session may have left.
		labels[protocol.LabelScheduleSilent] = ""
	}
	if _, err := r.sessions.Update(protocol.UpdateSessionRequest{SessionID: snap.ID, Labels: labels}); err != nil {
		return "", err
	}
	body := buildFireBody(sc, run)
	ag, err := r.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: body, TurnStallMinutes: r.stallOverride()})
	if err == nil {
		if queuedID := queuedPrompt(ag, body); queuedID != "" {
			// The session started a turn between the busy check and the send. A run never waits in a session's queue, where it would hold its slot doing nothing, so the prompt is withdrawn and the run deferred.
			// When the removal fails the session already took the prompt off its queue, so the run went through.
			if _, rmErr := r.sessions.RemoveQueuedMessage(snap.ID, queuedID); rmErr == nil {
				err = errBusy{sessionID: snap.ID, reason: protocol.ScheduleDeferSessionRunning}
			}
		}
	}
	if err != nil {
		if sc.Silent {
			_, _ = r.sessions.EndSilentRun(snap.ID, runID, false)
		}
		return "", err
	}
	return snap.ID, nil
}

func (r *Runner) launchNewSession(sc protocol.Schedule, run *protocol.ScheduleRun, ops WorkspaceOps) (string, error) {
	cwd, wsID := sc.Cwd, sc.WorkspaceID
	if err := checkRunCwd(cwd); err != nil {
		return "", err
	}
	if sc.Isolation != protocol.ScheduleIsolationNone {
		if ops == nil {
			return "", errors.New("per-run workspaces are unavailable")
		}
		ws, err := ops.CreateRunWorkspace(r.ctx, sc)
		if err != nil {
			return "", err
		}
		cwd, wsID = ws.Cwd, ws.ID
		run.WorkspaceID = ws.ID
		_ = r.store.SaveScheduleRun(*run)
	}
	title := "[Schedule] " + sc.Name
	if sc.Name == "" {
		title = "[Schedule] " + sc.ID
	}
	ag, err := r.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: wsID,
		Cwd:         cwd,
		Config: protocol.SessionConfig{
			Provider:       sc.Provider,
			Model:          sc.Model,
			Mode:           sc.Mode,
			ThinkingOption: sc.ThinkingOption,
			ProfileID:      sc.ProfileID,
			Title:          title,
			Labels:         runLabels(sc, run.ID),
		},
		Prompt:           runPrompt(sc, *run),
		TurnStallMinutes: r.stallOverride(),
	})
	if err != nil {
		// Without a session the per-run workspace is empty, so it is always archived.
		if run.WorkspaceID != "" {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
		return "", err
	}
	return ag.ID, nil
}

// await waits for the run's turn; on daemon shutdown the run is left "running", and the next daemon waits on if the turn outlived this one (see recoverLocked). A turn stopped by its account usage limit is waiting, not failed: the run follows the continuation at reset, and fails only if the continuation is canceled. A turn the stall watchdog stopped (after the schedules stall limit without progress) fails the run, which releases its slot. So does a turn someone stopped or interrupted, whose session is kept because its work is not done.
func (r *Runner) await(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) {
	overdue := func() bool { return false }
	if limit := sc.TimeLimit(); limit > 0 {
		var stopped atomic.Bool
		overdue = stopped.Load
		// A run of the previous daemon keeps the time it used already.
		t := time.AfterFunc(max(0, limit-r.now().Sub(run.StartedAt)), func() {
			if r.ctx.Err() == nil {
				stopped.Store(true)
				r.stopRun(run.SessionID)
			}
		})
		defer t.Stop()
	}
	waitRes, err := r.sessions.WaitForFinish(r.ctx, run.SessionID)
	for err == nil && waitRes.Session.Status == protocol.SessionStatusError && r.sessions.WaitForResume(r.ctx, run.SessionID) {
		waitRes, err = r.sessions.WaitForFinish(r.ctx, run.SessionID)
	}
	if r.ctx.Err() != nil {
		return
	}
	status, summary, errText := protocol.ScheduleRunCompleted, waitRes.LastMessage, ""
	switch {
	case err != nil:
		status, summary, errText = protocol.ScheduleRunFailed, "", err.Error()
	case overdue() && (waitRes.Canceled || waitRes.Session.Status == protocol.SessionStatusError):
		status, summary, errText = protocol.ScheduleRunFailed, "", fmt.Sprintf("the run was stopped at its time limit of %s", protocol.FormatEveryDuration(sc.TimeLimit()))
	case waitRes.Session.Status == protocol.SessionStatusError:
		status, summary, errText = protocol.ScheduleRunFailed, "", waitRes.Session.LastError
	case waitRes.Canceled:
		status, summary, errText = protocol.ScheduleRunFailed, "", "the session was stopped before the run finished"
	}
	run.Met = status == protocol.ScheduleRunCompleted && conditionMet(sc.Until, summary)
	switch {
	case sc.Silent:
		// A quiet round of a new-session schedule is archived with its workspace unless someone engaged with it meanwhile; an alerted or failed round stays visible whatever ArchiveOnFinish says.
		quiet := status == protocol.ScheduleRunCompleted && !r.runNotified(run.ID)
		archived, _ := r.sessions.EndSilentRun(run.SessionID, run.ID, quiet && !sc.TargetsSession())
		if archived && run.WorkspaceID != "" && ops != nil {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
	case sc.ArchiveOnFinish && !sc.TargetsSession() && !waitRes.Canceled:
		_, _ = r.sessions.Archive(run.SessionID, true)
		if run.WorkspaceID != "" && ops != nil {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
	}
	r.finish(sc.ID, run, status, summary, errText, false)
}

// stopRun ends the work of a run at its time limit: its turn, or its wait for a usage limit to reset.
func (r *Runner) stopRun(sessionID string) {
	if _, waiting := r.sessions.PendingResume(sessionID); waiting {
		no := false
		_, _ = r.sessions.SetUsageLimit(protocol.SessionUsageLimitSetRequest{SessionID: sessionID, AutoResume: &no})
		return
	}
	_ = r.sessions.Abort(sessionID)
}

// runNotified reports whether schedule_notify flagged the run while it was in flight.
func (r *Runner) runNotified(runID string) bool {
	run, ok, err := r.store.GetScheduleRun(runID)
	return err == nil && ok && run.Notified
}

// finish persists the run outcome, which it returns, and advances schedule bookkeeping; scheduled runs may complete the schedule. A skipped run does not count toward MaxRuns.
func (r *Runner) finish(scheduleID string, run protocol.ScheduleRun, status, summary, errText string, targetGone bool) protocol.ScheduleRun {
	fin := r.now()
	run.Status = status
	run.Summary = summary
	run.Error = errText
	run.FinishedAt = &fin

	r.reportRunActivity(run.ID, false)

	r.mu.Lock()
	// Notify may have flagged the run while it was in flight; the lock keeps that flag from being overwritten.
	if cur, ok, err := r.store.GetScheduleRun(run.ID); err == nil && ok && cur.Notified {
		run.Notified = true
	}
	_ = r.store.SaveScheduleRun(run)
	delete(r.inflight, scheduleID)
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok {
		// Deleted while the run was in flight.
		r.mu.Unlock()
		r.releaseSlot()
		return run
	}
	started := run.StartedAt
	sc.LastRunAt = &started
	sc.LastStatus = status
	// Whatever its outcome, a settled run ends the deferral; a deferral left behind would be retried on every reconcile tick.
	sc.Deferred = nil
	if _, had := r.deferred[scheduleID]; had {
		delete(r.deferred, scheduleID)
		r.deferredDirty = true
	}
	if status != protocol.ScheduleRunSkipped {
		sc.RunCount++
	}
	if !sc.Completed && (targetGone || run.Met || r.ranOnce(sc, run) || (!run.Manual && r.shouldComplete(sc))) {
		sc.Completed = true
		sc.Deferred = nil
		r.unregisterLocked(sc.ID)
		r.dropWaitingLocked(sc.ID)
	}
	saved, err := r.store.SaveSchedule(sc)
	if err == nil {
		r.fillNextRunLocked(&saved)
	}
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
	r.releaseSlot()
	// The next queued event, if any, starts now that the run's slot is free.
	go r.drain(scheduleID)
	return run
}

func (r *Runner) notify(sc protocol.Schedule) {
	if r.onUpdate != nil {
		r.onUpdate(sc)
	}
}
