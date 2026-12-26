//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// deleted turns a delete by ID that matched nothing into a "not found" error.
func deleted(res sql.Result, err error, what, id string) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return fmt.Errorf("%s %q not found", what, id)
}

// --- Session Profiles ---

func (s *Store) SaveProfile(p protocol.SessionProfile) (protocol.SessionProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.db.Exec(`
		INSERT INTO session_profiles(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, p.ID, string(b), p.UpdatedAt.UnixNano())
	if err == nil {
		s.profileChanges.Add(1)
	}
	return p, err
}

// ProfileChanges is a number that changes with every saved or deleted session profile, for those who keep the list in memory. Read it before ListProfiles, so a write in between is noticed the next time.
func (s *Store) ProfileChanges() uint64 { return s.profileChanges.Load() }

func (s *Store) ListProfiles() ([]protocol.SessionProfile, error) {
	rows, err := s.roDB().Query(`SELECT data FROM session_profiles ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SessionProfile
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p protocol.SessionProfile
		if json.Unmarshal([]byte(raw), &p) == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM session_profiles WHERE id = ?`, id)
	if err == nil {
		s.profileChanges.Add(1)
	}
	return err
}

// --- Plugin Settings ---

func (s *Store) GetPluginSettings(pluginID string) (map[string]any, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM plugin_settings WHERE plugin_id = ?`, pluginID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return map[string]any{}, nil
	}
	return m, nil
}

func (s *Store) SavePluginSettings(pluginID string, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if values == nil {
		values = map[string]any{}
	}
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO plugin_settings(plugin_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(plugin_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, pluginID, string(b), time.Now().UTC().UnixNano())
	return err
}

// --- Workflows & Runs ---

func (s *Store) SaveWorkflow(wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wf.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(wf)
	if err != nil {
		return wf, err
	}
	if s.stmts != nil && s.stmts.upsertWorkflow != nil {
		_, err = s.stmts.upsertWorkflow.Exec(wf.ID, string(b), wf.UpdatedAt.UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO workflows(id, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, wf.ID, string(b), wf.UpdatedAt.UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.setWorkflow(wf, b)
	}
	return wf, err
}

func (s *Store) GetWorkflow(id string) (protocol.WorkflowSpec, bool, error) {
	var gen uint64
	if s.cache != nil {
		if entry, ok, g := s.cache.getWorkflow(id); ok {
			if entry.hasRaw {
				var wf protocol.WorkflowSpec
				return wf, true, json.Unmarshal(entry.raw, &wf)
			}
			return entry.wf, true, nil
		} else {
			gen = g
		}
	}
	var (
		raw []byte
		err error
	)
	if s.stmts != nil && s.stmts.getWorkflow != nil {
		err = s.stmts.getWorkflow.QueryRow(id).Scan(&raw)
	} else {
		err = s.roDB().QueryRow(`SELECT data FROM workflows WHERE id = ?`, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.WorkflowSpec{}, false, nil
	}
	if err != nil {
		return protocol.WorkflowSpec{}, false, err
	}
	var wf protocol.WorkflowSpec
	if err := json.Unmarshal(raw, &wf); err != nil {
		return wf, true, err
	}
	if s.cache != nil {
		s.cache.cacheWorkflowRead(gen, wf, raw)
	}
	return wf, true, nil
}

func (s *Store) ListWorkflows() ([]protocol.WorkflowSpec, error) {
	var gen uint64
	if s.cache != nil {
		if out, rawByIdx, ok, g := s.cache.getWorkflowList(); ok {
			if rawByIdx != nil {
				for i, raw := range rawByIdx {
					if raw != nil {
						if err := json.Unmarshal(raw, &out[i]); err != nil {
							return nil, err
						}
					}
				}
			}
			return out, nil
		} else {
			gen = g
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listWorkflows != nil {
		rows, err = s.stmts.listWorkflows.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT id, data FROM workflows ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var (
		out     []protocol.WorkflowSpec
		ids     []string
		entries []cachedWorkflow
		id      string
		raw     sql.RawBytes
	)
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var wf protocol.WorkflowSpec
		if json.Unmarshal(raw, &wf) == nil {
			out = append(out, wf)
			if s.cache != nil {
				ids = append(ids, id)
				entries = append(entries, makeCachedWorkflow(wf, raw))
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setWorkflowList(gen, ids, entries)
	}
	return out, nil
}

// deleteOrphanedWorkflowRuns deletes the runs of workflow ?1 when it is gone, except those that still go on or wait at a gate: they are read again until they end.
const deleteOrphanedWorkflowRuns = `
	DELETE FROM workflow_runs WHERE workflow_id = ?1 AND NOT EXISTS (SELECT 1 FROM workflows WHERE id = ?1)
	AND CASE WHEN json_valid(data) THEN json_extract(data, '$.status') NOT IN ('running', 'waiting_gate') ELSE 1 END`

// DeleteWorkflow deletes a workflow and its runs. One that has not ended goes when it does (see SaveWorkflowRun).
func (s *Store) DeleteWorkflow(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	if err := deleted(res, err, "workflow", id); err != nil {
		return err
	}
	if _, err := tx.Exec(deleteOrphanedWorkflowRuns, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteWorkflow(id)
	}
	return nil
}

// SaveWorkflowRun saves a run. One that ended after its workflow was deleted leaves no record.
func (s *Store) SaveWorkflowRun(run protocol.WorkflowRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, run.ID, run.WorkflowID, string(b), run.StartedAt.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.Exec(deleteOrphanedWorkflowRuns, run.WorkflowID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListWorkflowRuns(workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	var (
		rows *sql.Rows
		err  error
	)
	if workflowID != "" {
		rows, err = s.roDB().Query(`SELECT data FROM workflow_runs WHERE workflow_id = ? ORDER BY started_at DESC LIMIT ?`, workflowID, limit)
	} else {
		rows, err = s.roDB().Query(`SELECT data FROM workflow_runs ORDER BY started_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	return scanWorkflowRuns(rows)
}

// ListUnfinishedWorkflowRuns returns the runs of workflowID, or of every workflow when it is "", that are queued, running or waiting, newest first. Such a run may be older than any number of finished ones.
func (s *Store) ListUnfinishedWorkflowRuns(workflowID string) ([]protocol.WorkflowRun, error) {
	rows, err := s.roDB().Query(`SELECT data FROM workflow_runs WHERE (? = '' OR workflow_id = ?) AND json_extract(data, '$.status') IN ('queued', 'running', 'waiting_gate') ORDER BY started_at DESC`, workflowID, workflowID)
	if err != nil {
		return nil, err
	}
	return scanWorkflowRuns(rows)
}

func (s *Store) GetWorkflowRun(id string) (protocol.WorkflowRun, bool, error) {
	var raw string
	var run protocol.WorkflowRun
	err := s.roDB().QueryRow(`SELECT data FROM workflow_runs WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return run, false, nil
	}
	if err != nil {
		return run, false, err
	}
	if err := json.Unmarshal([]byte(raw), &run); err != nil {
		return run, false, err
	}
	return run, true, nil
}

func scanWorkflowRuns(rows *sql.Rows) ([]protocol.WorkflowRun, error) {
	defer rows.Close()
	var out []protocol.WorkflowRun
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.WorkflowRun
		if json.Unmarshal([]byte(raw), &r) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// --- Connected Hosts (Hub) ---

func (s *Store) SaveConnectedHost(h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if h.CreatedAt.IsZero() {
		h.CreatedAt = now
	}
	b, err := json.Marshal(h)
	if err != nil {
		return h, err
	}
	_, err = s.db.Exec(`
		INSERT INTO connected_hosts(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, h.ID, string(b), now.UnixNano())
	return h, err
}

func (s *Store) ListConnectedHosts() ([]protocol.ConnectedHost, error) {
	rows, err := s.roDB().Query(`SELECT data FROM connected_hosts ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ConnectedHost
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var h protocol.ConnectedHost
		if json.Unmarshal([]byte(raw), &h) == nil {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteConnectedHost(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM connected_hosts WHERE id = ?`, id)
	return deleted(res, err, "connected host", id)
}

// --- Push Devices ---

func (s *Store) SavePushDevice(d protocol.PushDevice) (protocol.PushDevice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.RegisteredAt.IsZero() {
		d.RegisteredAt = time.Now().UTC()
	}
	b, err := json.Marshal(d)
	if err != nil {
		return d, err
	}
	_, err = s.db.Exec(`
		INSERT INTO push_devices(token, data, registered_at) VALUES (?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET data=excluded.data, registered_at=excluded.registered_at
	`, d.Token, string(b), d.RegisteredAt.UnixNano())
	return d, err
}

func (s *Store) ListPushDevices() ([]protocol.PushDevice, error) {
	rows, err := s.roDB().Query(`SELECT data FROM push_devices ORDER BY registered_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.PushDevice
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var d protocol.PushDevice
		if json.Unmarshal([]byte(raw), &d) == nil {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeletePushDevice(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM push_devices WHERE token = ?`, token)
	return err
}
