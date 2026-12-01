//go:build !js

package schedule

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"github.com/yldm/kaji/pkg/daemon/agent"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// Runner executes cron-based scheduled coding agents and records run history.
type Runner struct {
	mu       sync.Mutex
	store    *store.Store
	agents   *agent.Manager
	cron     *cron.Cron
	entries  map[string]cron.EntryID
	onUpdate func(protocol.Schedule)
}

func NewRunner(st *store.Store, am *agent.Manager, onUpdate func(protocol.Schedule)) (*Runner, error) {
	r := &Runner{
		store:    st,
		agents:   am,
		cron:     cron.New(),
		entries:  make(map[string]cron.EntryID),
		onUpdate: onUpdate,
	}
	list, err := st.ListSchedules()
	if err != nil {
		return nil, err
	}
	for _, sc := range list {
		if !sc.Paused {
			_ = r.registerLocked(sc)
		}
	}
	r.cron.Start()
	return r, nil
}

func (r *Runner) Close() {
	ctx := r.cron.Stop()
	<-ctx.Done()
}

func (r *Runner) List() ([]protocol.Schedule, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range list {
		if eid, ok := r.entries[list[i].ID]; ok {
			next := r.cron.Entry(eid).Next
			if !next.IsZero() {
				list[i].NextRunAt = &next
			}
		}
	}
	return list, nil
}

func (r *Runner) Create(sc protocol.Schedule) (protocol.Schedule, error) {
	if sc.ID == "" {
		sc.ID = "sched-" + uuid.NewString()[:8]
	}
	if _, err := cron.ParseStandard(sc.Cron); err != nil {
		return sc, fmt.Errorf("invalid cron expression %q: %w", sc.Cron, err)
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		return sc, err
	}
	r.mu.Lock()
	if !saved.Paused {
		_ = r.registerLocked(saved)
	}
	r.mu.Unlock()
	r.notify(saved)
	return saved, nil
}

func (r *Runner) Update(sc protocol.Schedule) (protocol.Schedule, error) {
	if _, err := cron.ParseStandard(sc.Cron); err != nil {
		return sc, fmt.Errorf("invalid cron expression %q: %w", sc.Cron, err)
	}
	saved, err := r.store.SaveSchedule(sc)
	if err != nil {
		return sc, err
	}
	r.mu.Lock()
	if eid, ok := r.entries[saved.ID]; ok {
		r.cron.Remove(eid)
		delete(r.entries, saved.ID)
	}
	if !saved.Paused {
		_ = r.registerLocked(saved)
	}
	r.mu.Unlock()
	r.notify(saved)
	return saved, nil
}

func (r *Runner) Delete(id string) error {
	r.mu.Lock()
	if eid, ok := r.entries[id]; ok {
		r.cron.Remove(eid)
		delete(r.entries, id)
	}
	r.mu.Unlock()
	return r.store.DeleteSchedule(id)
}

func (r *Runner) Logs(scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	return r.store.ListScheduleRuns(scheduleID, limit)
}

// RunOnce triggers an immediate execution of the schedule.
func (r *Runner) RunOnce(scheduleID string) (protocol.ScheduleRun, error) {
	list, err := r.store.ListSchedules()
	if err != nil {
		return protocol.ScheduleRun{}, err
	}
	for _, sc := range list {
		if sc.ID == scheduleID {
			return r.execute(sc), nil
		}
	}
	return protocol.ScheduleRun{}, fmt.Errorf("schedule %q not found", scheduleID)
}

func (r *Runner) registerLocked(sc protocol.Schedule) error {
	id := sc.ID
	eid, err := r.cron.AddFunc(sc.Cron, func() {
		_, _ = r.RunOnce(id)
	})
	if err != nil {
		return err
	}
	r.entries[id] = eid
	return nil
}

func (r *Runner) execute(sc protocol.Schedule) protocol.ScheduleRun {
	now := time.Now().UTC()
	run := protocol.ScheduleRun{
		ID:         "run-" + uuid.NewString()[:8],
		ScheduleID: sc.ID,
		Status:     "running",
		StartedAt:  now,
	}
	_ = r.store.SaveScheduleRun(run)

	ag, err := r.agents.Create(protocol.CreateAgentRequest{
		WorkspaceID: sc.WorkspaceID,
		Cwd:         sc.Cwd,
		Config: protocol.AgentConfig{
			Provider: sc.Provider,
			Model:    sc.Model,
			Mode:     sc.Mode,
			Title:    "[Schedule] " + sc.Name,
		},
		Prompt: sc.Prompt,
	})
	if err != nil {
		fin := time.Now().UTC()
		run.Status = "failed"
		run.Error = err.Error()
		run.FinishedAt = &fin
		_ = r.store.SaveScheduleRun(run)
		sc.LastRunAt = &now
		sc.LastStatus = "failed"
		_, _ = r.store.SaveSchedule(sc)
		r.notify(sc)
		return run
	}
	run.AgentID = ag.ID
	_ = r.store.SaveScheduleRun(run)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		waitRes, _ := r.agents.WaitForFinish(ctx, ag.ID)
		fin := time.Now().UTC()
		run.FinishedAt = &fin
		if waitRes.Agent.Status == protocol.AgentStatusError {
			run.Status = "failed"
			run.Error = waitRes.Agent.LastError
		} else {
			run.Status = "completed"
			run.Summary = waitRes.LastMessage
		}
		_ = r.store.SaveScheduleRun(run)
		sc.LastRunAt = &now
		sc.LastStatus = run.Status
		_, _ = r.store.SaveSchedule(sc)
		r.notify(sc)
	}()

	return run
}

func (r *Runner) notify(sc protocol.Schedule) {
	if r.onUpdate != nil {
		r.onUpdate(sc)
	}
}
