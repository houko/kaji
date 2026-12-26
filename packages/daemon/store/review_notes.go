//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const reviewNotesSchema = `
CREATE TABLE IF NOT EXISTS review_notes (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_review_notes_ws ON review_notes(workspace_id, created_at);
`

func (s *Store) migrateReviewNotes() error {
	_, err := s.db.Exec(reviewNotesSchema)
	return err
}

// SaveReviewNote inserts or replaces a diff review note; a new note gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveReviewNote(n protocol.ReviewNote) (protocol.ReviewNote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	n.UpdatedAt = now
	// Outdated is computed on each fetch, never stored.
	n.Outdated = false
	b, err := json.Marshal(n)
	if err != nil {
		return n, err
	}
	_, err = s.db.Exec(`
		INSERT INTO review_notes(id, workspace_id, data, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, data=excluded.data
	`, n.ID, n.WorkspaceID, string(b), n.CreatedAt.UnixNano())
	return n, err
}

// GetReviewNote returns one note by ID.
func (s *Store) GetReviewNote(id string) (protocol.ReviewNote, bool, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM review_notes WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.ReviewNote{}, false, nil
	}
	if err != nil {
		return protocol.ReviewNote{}, false, err
	}
	var n protocol.ReviewNote
	return n, true, json.Unmarshal([]byte(raw), &n)
}

// ListReviewNotes returns a workspace's notes in the order they were written.
func (s *Store) ListReviewNotes(workspaceID string) ([]protocol.ReviewNote, error) {
	rows, err := s.roDB().Query(`SELECT data FROM review_notes WHERE workspace_id = ? ORDER BY created_at ASC, rowid ASC`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ReviewNote
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var n protocol.ReviewNote
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeleteReviewNotes deletes a workspace's notes with ids, or all of them when ids is empty.
func (s *Store) DeleteReviewNotes(workspaceID string, ids []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) == 0 {
		_, err := s.db.Exec(`DELETE FROM review_notes WHERE workspace_id = ?`, workspaceID)
		return err
	}
	args := []any{workspaceID}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.Exec(`DELETE FROM review_notes WHERE workspace_id = ? AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	return err
}
