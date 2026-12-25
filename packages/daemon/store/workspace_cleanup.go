//go:build !js

package store

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceCleanupRunLimit is how many cleanup run receipts the store keeps (Orca WORKSPACE_CLEANUP_REPORT_RUN_LIMIT).
const WorkspaceCleanupRunLimit = 20

const workspaceCleanupSchema = `
CREATE TABLE IF NOT EXISTS workspace_cleanup_runs (
	id TEXT PRIMARY KEY,
	started_at INTEGER NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_workspace_cleanup_runs_started ON workspace_cleanup_runs(started_at DESC);
`

func (s *Store) migrateWorkspaceCleanup() error {
	_, err := s.db.Exec(workspaceCleanupSchema)
	return err
}

// SaveWorkspaceCleanupRun records a cleanup run receipt and drops the oldest beyond WorkspaceCleanupRunLimit.
func (s *Store) SaveWorkspaceCleanupRun(run protocol.WorkspaceCleanupRun) error {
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
		INSERT INTO workspace_cleanup_runs(id, started_at, data) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, run.ID, run.StartedAt.UnixNano(), string(b)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM workspace_cleanup_runs WHERE id NOT IN (SELECT id FROM workspace_cleanup_runs ORDER BY started_at DESC LIMIT ?)`, WorkspaceCleanupRunLimit); err != nil {
		return err
	}
	return tx.Commit()
}

// ListWorkspaceCleanupRuns returns the kept cleanup run receipts, newest first.
func (s *Store) ListWorkspaceCleanupRuns() ([]protocol.WorkspaceCleanupRun, error) {
	rows, err := s.roDB().Query(`SELECT data FROM workspace_cleanup_runs ORDER BY started_at DESC LIMIT ?`, WorkspaceCleanupRunLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.WorkspaceCleanupRun
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var run protocol.WorkspaceCleanupRun
		if err := json.Unmarshal(raw, &run); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}
