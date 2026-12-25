//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const restacksSchema = `
CREATE TABLE IF NOT EXISTS restacks (
	id TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL,
	status TEXT NOT NULL,
	data TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_restacks_status ON restacks(status, created_at);
CREATE INDEX IF NOT EXISTS idx_restacks_ws ON restacks(workspace_id);
`

func (s *Store) migrateRestacks() error {
	_, err := s.db.Exec(restacksSchema)
	return err
}

// SaveRestack inserts or replaces a restack; a new one gets CreatedAt, and every save sets UpdatedAt.
func (s *Store) SaveRestack(r protocol.Restack) (protocol.Restack, error) {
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
		INSERT INTO restacks(id, workspace_id, status, data, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, status=excluded.status, data=excluded.data
	`, r.ID, r.WorkspaceID, string(r.Status), string(b), r.CreatedAt.UnixNano())
	return r, err
}

// GetRestack returns one restack by ID.
func (s *Store) GetRestack(id string) (protocol.Restack, bool, error) {
	var raw []byte
	err := s.roDB().QueryRow(`SELECT data FROM restacks WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Restack{}, false, nil
	}
	if err != nil {
		return protocol.Restack{}, false, err
	}
	var r protocol.Restack
	return r, true, json.Unmarshal(raw, &r)
}

// ListPendingRestacks returns the restacks still waiting for their session's turn to end, oldest first.
func (s *Store) ListPendingRestacks() ([]protocol.Restack, error) {
	rows, err := s.roDB().Query(`SELECT data FROM restacks WHERE status = ? ORDER BY created_at ASC, rowid ASC`, string(protocol.RestackPending))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.Restack
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.Restack
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteRestack removes a restack.
func (s *Store) DeleteRestack(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM restacks WHERE id = ?`, id)
	return err
}

// FindTimelineRowByItemID returns the active timeline row of sessionID whose item has itemID, such as the user row of a prompt sent with a client message ID.
func (s *Store) FindTimelineRowByItemID(sessionID, itemID string) (protocol.TimelineRow, bool, error) {
	if itemID == "" {
		return protocol.TimelineRow{}, false, nil
	}
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.findTimelineByItemID != nil {
		q, err = s.stmts.findTimelineByItemID.Query(sessionID, itemID)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND item_id != '' AND item_id = ? AND retired = 0 ORDER BY seq DESC LIMIT 1`, sessionID, itemID)
	}
	if err != nil {
		return protocol.TimelineRow{}, false, err
	}
	rows, err := scanTimelineRows(sessionID, q, 1)
	if err != nil || len(rows) == 0 {
		return protocol.TimelineRow{}, false, err
	}
	return rows[0], true, nil
}
