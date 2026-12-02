//go:build !js

package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm/kaji/pkg/daemon/agent"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// WorkspaceOps lets the runner create and archive the per-run workspaces used by isolated schedules.
type WorkspaceOps interface {
	CreateRunWorkspace(ctx context.Context, sc protocol.Schedule) (protocol.Workspace, error)
	ArchiveWorkspace(ctx context.Context, workspaceID string) error
}

// ErrScheduleCompleted is returned when pausing, resuming or running a schedule that reached its end.
var ErrScheduleCompleted = errors.New("schedule is already completed")

// errTargetGone marks a run that can never succeed again (target agent deleted/archived or cwd removed); the schedule is completed instead of retried.
type errTargetGone struct{ msg string }

func (e errTargetGone) Error() string { return e.msg }

// Runner executes cron or interval scheduled agents (new agents or heartbeats into an existing agent) and records run history.
type Runner struct {
	mu       sync.Mutex
	store    *store.Store
	agents   *agent.Manager
	cron     *cron.Cron
	entries  map[string]cron.EntryID
	expiry   map[string]*time.Timer
	inflight map[string]bool
	onUpdate func(protocol.Schedule)
	ws       WorkspaceOps

	ctx    context.Context
	cancel context.CancelFunc
	now    func() time.Time
}

func NewRunner(st *store.Store, am *agent.Manager, onUpdate func(protocol.Schedule)) (*Runner, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		store:    st,
		agents:   am,
		cron:     cron.New(),
		entries:  make(map[string]cron.EntryID),
		expiry:   make(map[string]*time.Timer),
		inflight: make(map[string]bool),
		onUpdate: onUpdate,
		ctx:      ctx,
		cancel:   cancel,
		now:      func() time.Time { return time.Now().UTC() },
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
		_ = r.registerLocked(sc)
	}
	r.mu.Unlock()
	r.cron.Start()
	return r, nil
}

// SetWorkspaceOps wires workspace creation/archival for schedules with Isolation set.
func (r *Runner) SetWorkspaceOps(ops WorkspaceOps) {
	r.mu.Lock()
	r.ws = ops
	r.mu.Unlock()
}

func (r *Runner) Close() {
	ctx := r.cron.Stop()
	<-ctx.Done()
	r.cancel()
	r.mu.Lock()
	for id, t := range r.expiry {
		t.Stop()
		delete(r.expiry, id)
	}
	r.mu.Unlock()
}

// recoverLocked fails runs interrupted by a daemon restart and completes schedules whose target or limits are gone.
func (r *Runner) recoverLocked(sc protocol.Schedule) protocol.Schedule {
	if runs, err := r.store.ListScheduleRuns(sc.ID, 20); err == nil {
		for _, run := range runs {
			if run.Status != protocol.ScheduleRunRunning {
				continue
			}
			fin := r.now()
			run.Status = protocol.ScheduleRunFailed
			run.Error = "Daemon restarted before the scheduled run completed"
			run.FinishedAt = &fin
			_ = r.store.SaveScheduleRun(run)
		}
	}
	if sc.Completed {
		return sc
	}
	complete := r.shouldComplete(sc)
	if sc.TargetsAgent() {
		if snap, ok := r.agents.Get(sc.TargetAgentID); !ok || snap.Archived {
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

func (r *Runner) List() ([]protocol.Schedule, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range list {
		r.fillNextRunLocked(&list[i])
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
		next := r.cron.Entry(eid).Next
		if !next.IsZero() {
			sc.NextRunAt = &next
		}
	}
}

func (r *Runner) load(id string) (protocol.Schedule, bool, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return protocol.Schedule{}, false, err
	}
	for _, sc := range list {
		if sc.ID == id {
			return sc, true, nil
		}
	}
	return protocol.Schedule{}, false, nil
}

// validate normalizes user-editable fields and rejects invalid cadence, timezone, limits or targets. keptTarget is the target already stored for the schedule: it is not re-checked, so a schedule whose agent was archived can still be paused, renamed or deleted.
func (r *Runner) validate(sc *protocol.Schedule, keptTarget string) error {
	sc.Prompt = strings.TrimSpace(sc.Prompt)
	sc.Name = strings.TrimSpace(sc.Name)
	sc.Cron = strings.TrimSpace(sc.Cron)
	sc.Timezone = strings.TrimSpace(sc.Timezone)
	sc.TargetAgentID = strings.TrimSpace(sc.TargetAgentID)
	if sc.Prompt == "" {
		return errors.New("schedule prompt is required")
	}
	if _, err := scheduleSpec(*sc); err != nil {
		return err
	}
	if sc.MaxRuns < 0 {
		return errors.New("maxRuns must be a positive integer")
	}
	switch sc.Isolation {
	case protocol.ScheduleIsolationNone, protocol.ScheduleIsolationLocal, protocol.ScheduleIsolationWorktree:
	default:
		return fmt.Errorf("invalid isolation %q (expected local or worktree)", sc.Isolation)
	}
	if sc.TargetsAgent() {
		snap, ok := r.agents.Get(sc.TargetAgentID)
		if sc.TargetAgentID != keptTarget {
			if !ok {
				return fmt.Errorf("agent %q not found", sc.TargetAgentID)
			}
			if snap.Archived {
				return fmt.Errorf("agent %q is archived", sc.TargetAgentID)
			}
		}
		sc.IsHeartbeat = true
		if ok && sc.WorkspaceID == "" {
			sc.WorkspaceID = snap.WorkspaceID
		}
		if ok && sc.Cwd == "" {
			sc.Cwd = snap.Cwd
		}
	}
	return nil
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

// scheduleSpec resolves the cadence into a robfig schedule: a fixed interval for EveryMs, else Cron evaluated in Timezone.
func scheduleSpec(sc protocol.Schedule) (cron.Schedule, error) {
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
	if strings.TrimSpace(sc.Cron) == "" {
		return nil, errors.New("schedule requires a cron expression or an interval")
	}
	if strings.Contains(sc.Cron, "TZ=") {
		return nil, errors.New("set the timezone field instead of a CRON_TZ prefix")
	}
	spec := sc.Cron
	if tz := strings.TrimSpace(sc.Timezone); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
		}
		spec = "CRON_TZ=" + tz + " " + spec
	}
	parsed, err := cron.ParseStandard(spec)
	if err != nil {
		return nil, fmt.Errorf("invalid cron expression %q: %w", sc.Cron, err)
	}
	return parsed, nil
}

func (r *Runner) Create(sc protocol.Schedule) (protocol.Schedule, error) {
	if sc.ID == "" {
		sc.ID = "sched-" + uuid.NewString()[:8]
	}
	if err := r.validate(&sc, ""); err != nil {
		return sc, err
	}
	if sc.ExpiresAt != nil && !sc.ExpiresAt.After(r.now()) {
		return sc, errors.New("expiresAt must be in the future")
	}
	sc.RunCount = 0
	sc.Completed = false
	sc.LastRunAt = nil
	sc.LastStatus = ""
	sc.NextRunAt = nil
	r.mu.Lock()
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

// Update replaces the user-editable fields of a schedule; run bookkeeping (RunCount, LastRun*, Completed) stays daemon-owned.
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
	if err := r.validate(&sc, cur.TargetAgentID); err != nil {
		r.mu.Unlock()
		return sc, err
	}
	if cur.Completed && cur.Paused != sc.Paused {
		r.mu.Unlock()
		return cur, ErrScheduleCompleted
	}
	sc.CreatedAt = cur.CreatedAt
	sc.RunCount = cur.RunCount
	sc.LastRunAt = cur.LastRunAt
	sc.LastStatus = cur.LastStatus
	sc.Completed = cur.Completed
	sc.NextRunAt = nil
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		r.mu.Unlock()
		return sc, err
	}
	r.unregisterLocked(saved.ID)
	if !saved.Paused && !saved.Completed {
		_ = r.registerLocked(saved)
	}
	r.fillNextRunLocked(&saved)
	r.mu.Unlock()
	r.notify(saved)
	return saved, nil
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
	r.mu.Unlock()
	return r.store.DeleteSchedule(id)
}

func (r *Runner) Logs(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	return r.store.ListScheduleRuns(scheduleID, limit)
}

// RunOnce triggers an immediate manual run; it does not move the cadence or complete the schedule.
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
	return r.start(sc, true)
}

// fire is the cadence callback: it skips paused/completed schedules and overlapping runs, and completes schedules past their limits.
func (r *Runner) fire(id string) {
	sc, ok, err := r.load(id)
	if err != nil || !ok || sc.Paused || sc.Completed {
		return
	}
	if r.shouldComplete(sc) {
		r.complete(id)
		return
	}
	_, _ = r.start(sc, false)
}

func (r *Runner) shouldComplete(sc protocol.Schedule) bool {
	if sc.ExpiresAt != nil && !r.now().Before(*sc.ExpiresAt) {
		return true
	}
	return sc.MaxRuns > 0 && sc.RunCount >= sc.MaxRuns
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
	r.unregisterLocked(id)
	saved, err := r.store.SaveSchedule(sc)
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
}

func (r *Runner) registerLocked(sc protocol.Schedule) error {
	spec, err := scheduleSpec(sc)
	if err != nil {
		return err
	}
	id := sc.ID
	r.entries[id] = r.cron.Schedule(spec, cron.FuncJob(func() { r.fire(id) }))
	if sc.ExpiresAt != nil {
		r.expiry[id] = time.AfterFunc(time.Until(*sc.ExpiresAt), func() {
			if cur, ok, err := r.load(id); err == nil && ok && r.shouldComplete(cur) {
				r.complete(id)
			}
		})
	}
	return nil
}

func (r *Runner) unregisterLocked(id string) {
	if eid, ok := r.entries[id]; ok {
		r.cron.Remove(eid)
		delete(r.entries, id)
	}
	if t, ok := r.expiry[id]; ok {
		t.Stop()
		delete(r.expiry, id)
	}
}

// buildFireBody mirrors Paseo's heartbeat prompt: a heading identifying the schedule run followed by the prompt.
func buildFireBody(sc protocol.Schedule, runID string) string {
	heading := fmt.Sprintf("Schedule fired (id=%s, run=%s).", sc.ID, runID)
	if sc.Name != "" {
		heading = fmt.Sprintf("Schedule %q fired (id=%s, run=%s).", sc.Name, sc.ID, runID)
	}
	return heading + "\n" + sc.Prompt
}

// start records a running run and launches it; the turn is awaited in the background and finish() settles the schedule.
func (r *Runner) start(sc protocol.Schedule, manual bool) (protocol.ScheduleRun, error) {
	r.mu.Lock()
	if r.inflight[sc.ID] {
		r.mu.Unlock()
		return protocol.ScheduleRun{}, fmt.Errorf("schedule %q already has a running run", sc.ID)
	}
	r.inflight[sc.ID] = true
	ops := r.ws
	r.mu.Unlock()

	run := protocol.ScheduleRun{
		ID:         "run-" + uuid.NewString()[:8],
		ScheduleID: sc.ID,
		Status:     protocol.ScheduleRunRunning,
		StartedAt:  r.now(),
		Manual:     manual,
	}
	_ = r.store.SaveScheduleRun(run)

	var agentID string
	var err error
	if sc.TargetsAgent() {
		agentID, err = r.promptTargetAgent(sc, run.ID)
	} else {
		agentID, err = r.launchNewAgent(sc, &run, ops)
	}
	if err != nil {
		_, gone := err.(errTargetGone)
		r.finish(sc.ID, run, protocol.ScheduleRunFailed, "", err.Error(), gone)
		return run, nil
	}
	run.AgentID = agentID
	_ = r.store.SaveScheduleRun(run)

	go r.await(sc, run, ops)
	return run, nil
}

func (r *Runner) promptTargetAgent(sc protocol.Schedule, runID string) (string, error) {
	snap, ok := r.agents.Get(sc.TargetAgentID)
	if !ok {
		return "", errTargetGone{fmt.Sprintf("agent %s no longer exists", sc.TargetAgentID)}
	}
	if snap.Archived || snap.Status == protocol.AgentStatusClosed {
		return "", errTargetGone{fmt.Sprintf("agent %s is archived", sc.TargetAgentID)}
	}
	if snap.Status == protocol.AgentStatusRunning || snap.Status == protocol.AgentStatusInitializing {
		return "", fmt.Errorf("agent %s already has an active run", snap.ID)
	}
	if _, err := r.agents.SendMessage(protocol.SendAgentMessageRequest{AgentID: snap.ID, Text: buildFireBody(sc, runID)}); err != nil {
		return "", err
	}
	return snap.ID, nil
}

func (r *Runner) launchNewAgent(sc protocol.Schedule, run *protocol.ScheduleRun, ops WorkspaceOps) (string, error) {
	cwd, wsID := sc.Cwd, sc.WorkspaceID
	if cwd != "" {
		if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
			return "", errTargetGone{fmt.Sprintf("working directory %s no longer exists", cwd)}
		}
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
	ag, err := r.agents.Create(protocol.CreateAgentRequest{
		WorkspaceID: wsID,
		Cwd:         cwd,
		Config: protocol.AgentConfig{
			Provider:       sc.Provider,
			Model:          sc.Model,
			Mode:           sc.Mode,
			ThinkingOption: sc.ThinkingOption,
			Title:          title,
			Labels:         map[string]string{"kaji.schedule-id": sc.ID, "kaji.schedule-run": run.ID},
		},
		Prompt: sc.Prompt,
	})
	if err != nil {
		// Without an agent the per-run workspace is empty, so it is always archived.
		if run.WorkspaceID != "" {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
		return "", err
	}
	return ag.ID, nil
}

// await waits for the run's turn; on daemon shutdown the run is left "running" and failed on the next start.
func (r *Runner) await(sc protocol.Schedule, run protocol.ScheduleRun, ops WorkspaceOps) {
	waitRes, err := r.agents.WaitForFinish(r.ctx, run.AgentID)
	if r.ctx.Err() != nil {
		return
	}
	status, summary, errText := protocol.ScheduleRunCompleted, waitRes.LastMessage, ""
	switch {
	case err != nil:
		status, summary, errText = protocol.ScheduleRunFailed, "", err.Error()
	case waitRes.Agent.Status == protocol.AgentStatusError:
		status, summary, errText = protocol.ScheduleRunFailed, "", waitRes.Agent.LastError
	}
	if sc.ArchiveOnFinish && !sc.TargetsAgent() {
		_, _ = r.agents.Archive(run.AgentID, true)
		if run.WorkspaceID != "" && ops != nil {
			_ = ops.ArchiveWorkspace(r.ctx, run.WorkspaceID)
		}
	}
	r.finish(sc.ID, run, status, summary, errText, false)
}

// finish persists the run outcome and advances schedule bookkeeping; scheduled runs may complete the schedule.
func (r *Runner) finish(scheduleID string, run protocol.ScheduleRun, status, summary, errText string, targetGone bool) {
	fin := r.now()
	run.Status = status
	run.Summary = summary
	run.Error = errText
	run.FinishedAt = &fin
	_ = r.store.SaveScheduleRun(run)

	r.mu.Lock()
	delete(r.inflight, scheduleID)
	sc, ok, err := r.load(scheduleID)
	if err != nil || !ok {
		// Deleted while the run was in flight.
		r.mu.Unlock()
		return
	}
	started := run.StartedAt
	sc.LastRunAt = &started
	sc.LastStatus = status
	sc.RunCount++
	if !sc.Completed && (targetGone || (!run.Manual && r.shouldComplete(sc))) {
		sc.Completed = true
		r.unregisterLocked(sc.ID)
	}
	saved, err := r.store.SaveSchedule(sc)
	if err == nil {
		r.fillNextRunLocked(&saved)
	}
	r.mu.Unlock()
	if err == nil {
		r.notify(saved)
	}
}

func (r *Runner) notify(sc protocol.Schedule) {
	if r.onUpdate != nil {
		r.onUpdate(sc)
	}
}
