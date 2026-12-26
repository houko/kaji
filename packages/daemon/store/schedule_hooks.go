//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const scheduleHooksSchema = `
CREATE TABLE IF NOT EXISTS schedule_hook_outages (
	schedule_id TEXT PRIMARY KEY,
	first_failed_at INTEGER NOT NULL,
	last_escalated_at INTEGER NOT NULL DEFAULT 0
);
`

// ScheduleHookOutage is an unrecovered streak of transient pre-run gate failures: when it began and when it last alerted the user (zero if never).
type ScheduleHookOutage struct {
	FirstFailedAt   time.Time
	LastEscalatedAt time.Time
}

func (s *Store) migrateScheduleHooks() error {
	_, err := s.db.Exec(scheduleHooksSchema)
	return err
}

// ScheduleHookOutage returns the schedule's open transient gate outage, if any.
func (s *Store) ScheduleHookOutage(scheduleID string) (ScheduleHookOutage, bool, error) {
	var first, escalated int64
	err := s.roDB().QueryRow(`SELECT first_failed_at, last_escalated_at FROM schedule_hook_outages WHERE schedule_id = ?`, scheduleID).Scan(&first, &escalated)
	if errors.Is(err, sql.ErrNoRows) {
		return ScheduleHookOutage{}, false, nil
	}
	if err != nil {
		return ScheduleHookOutage{}, false, err
	}
	out := ScheduleHookOutage{FirstFailedAt: time.Unix(0, first).UTC()}
	if escalated != 0 {
		out.LastEscalatedAt = time.Unix(0, escalated).UTC()
	}
	return out, true, nil
}

// SaveScheduleHookOutage records the schedule's open transient gate outage.
func (s *Store) SaveScheduleHookOutage(scheduleID string, o ScheduleHookOutage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var escalated int64
	if !o.LastEscalatedAt.IsZero() {
		escalated = o.LastEscalatedAt.UnixNano()
	}
	_, err := s.db.Exec(`
		INSERT INTO schedule_hook_outages(schedule_id, first_failed_at, last_escalated_at) VALUES (?, ?, ?)
		ON CONFLICT(schedule_id) DO UPDATE SET first_failed_at=excluded.first_failed_at, last_escalated_at=excluded.last_escalated_at
	`, scheduleID, o.FirstFailedAt.UnixNano(), escalated)
	return err
}

// ClearScheduleHookOutage ends the schedule's transient gate outage once the gate recovers or fails for another reason.
func (s *Store) ClearScheduleHookOutage(scheduleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM schedule_hook_outages WHERE schedule_id = ?`, scheduleID)
	return err
}

// GetScheduleRun returns one run by ID.
func (s *Store) GetScheduleRun(id string) (protocol.ScheduleRun, bool, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM schedule_runs WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ScheduleRun{}, false, nil
	}
	if err != nil {
		return protocol.ScheduleRun{}, false, err
	}
	var r protocol.ScheduleRun
	return r, true, json.Unmarshal([]byte(raw), &r)
}

// DeleteScheduleRun removes a run that never reached its session, such as one deferred because its session turned busy at dispatch.
func (s *Store) DeleteScheduleRun(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM schedule_runs WHERE id = ?`, id)
	return err
}
