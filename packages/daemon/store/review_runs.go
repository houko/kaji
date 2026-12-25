//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const reviewRunsSchema = `
CREATE TABLE IF NOT EXISTS review_runs (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	session_id TEXT NOT NULL,
	reviewer_session_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_review_runs_ws ON review_runs(workspace_id, created_at);
CREATE INDEX IF NOT EXISTS idx_review_runs_reviewer ON review_runs(reviewer_session_id);
CREATE INDEX IF NOT EXISTS idx_review_runs_reviewer_created ON review_runs(reviewer_session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_review_runs_status ON review_runs(status, created_at);
`

func (s *Store) migrateReviewRuns() error {
	_, err := s.db.Exec(reviewRunsSchema)
	return err
}

// SaveReviewRun inserts or replaces a review run; a new run gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveReviewRun(r protocol.ReviewRun) (protocol.ReviewRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	r.UpdatedAt = now
	b, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	_, err = s.db.Exec(`
		INSERT INTO review_runs(id, workspace_id, session_id, reviewer_session_id, status, data, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, session_id=excluded.session_id, reviewer_session_id=excluded.reviewer_session_id, status=excluded.status, data=excluded.data
	`, r.ID, r.WorkspaceID, r.SessionID, r.ReviewerSessionID, string(r.Status), string(b), r.CreatedAt.UnixNano())
	return r, err
}

// GetReviewRun returns one run by ID.
func (s *Store) GetReviewRun(id string) (protocol.ReviewRun, bool, error) {
	return s.reviewRunWhere(`id = ?`, id)
}

// ReviewRunByReviewer returns the run whose reviewer session is sessionID.
func (s *Store) ReviewRunByReviewer(sessionID string) (protocol.ReviewRun, bool, error) {
	return s.reviewRunWhere(`reviewer_session_id = ?`, sessionID)
}

func (s *Store) reviewRunWhere(cond string, arg string) (protocol.ReviewRun, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM review_runs WHERE `+cond+` ORDER BY created_at DESC LIMIT 1`, arg).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ReviewRun{}, false, nil
	}
	if err != nil {
		return protocol.ReviewRun{}, false, err
	}
	var r protocol.ReviewRun
	return r, true, json.Unmarshal(raw, &r)
}

// ListReviewRuns returns a workspace's newest runs first, at most limit of them.
func (s *Store) ListReviewRuns(workspaceID string, limit int) ([]protocol.ReviewRun, error) {
	return s.queryReviewRuns(`SELECT data FROM review_runs WHERE workspace_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, workspaceID, limit)
}

// ListRunningReviewRuns returns every run whose reviewer is still working, oldest first.
func (s *Store) ListRunningReviewRuns() ([]protocol.ReviewRun, error) {
	return s.queryReviewRuns(`SELECT data FROM review_runs WHERE status = ? ORDER BY created_at ASC`, string(protocol.ReviewStatusRunning))
}

// ListPendingReviewSends returns the done runs waiting to send their findings to an idle session, oldest first.
func (s *Store) ListPendingReviewSends() ([]protocol.ReviewRun, error) {
	return s.queryReviewRuns(`SELECT data FROM review_runs WHERE status = ? AND json_extract(data, '$.sendPending') = 1 ORDER BY created_at ASC`, string(protocol.ReviewStatusDone))
}

func (s *Store) queryReviewRuns(query string, args ...any) ([]protocol.ReviewRun, error) {
	rows, err := s.roDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ReviewRun
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.ReviewRun
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
