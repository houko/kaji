//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session moves keep both ends in the store: the moves this daemon sends (one SessionMoveSnapshot each) and the imports it received, keyed by copy id so an import that arrives again returns its first result.
const sessionMovesSchema = `
CREATE TABLE IF NOT EXISTS session_moves (
	id TEXT PRIMARY KEY,
	session_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_moves_updated ON session_moves(updated_at DESC);
CREATE TABLE IF NOT EXISTS session_imports (
	copy_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// Session import states.
const (
	SessionImportRunning = "importing"
	SessionImportDone    = "done"
	SessionImportFailed  = "failed"
)

// SessionImportRecord is one import this daemon received for a copy id.
type SessionImportRecord struct {
	CopyID string                        `json:"copyId"`
	Status string                        `json:"status"`
	Result *protocol.SessionImportResult `json:"result,omitempty"`
	Error  string                        `json:"error,omitempty"`
}

func (s *Store) migrateSessionMoves() error {
	_, err := s.db.Exec(sessionMovesSchema)
	return err
}

// SaveSessionMove inserts or replaces one outgoing move.
func (s *Store) SaveSessionMove(m protocol.SessionMoveSnapshot) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO session_moves(id, session_id, data, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, m.ID, m.SessionID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListSessionMoves returns the newest outgoing moves first, at most limit of them.
func (s *Store) ListSessionMoves(limit int) ([]protocol.SessionMoveSnapshot, error) {
	rows, err := s.roDB().Query(`SELECT data FROM session_moves ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SessionMoveSnapshot
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m protocol.SessionMoveSnapshot
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveSessionImport inserts or replaces the import record of a copy id.
func (s *Store) SaveSessionImport(rec SessionImportRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO session_imports(copy_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(copy_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, rec.CopyID, string(b), time.Now().UTC().UnixNano())
	return err
}

// GetSessionImport loads the import record of a copy id.
func (s *Store) GetSessionImport(copyID string) (SessionImportRecord, bool, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM session_imports WHERE copy_id = ?`, copyID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionImportRecord{}, false, nil
	}
	if err != nil {
		return SessionImportRecord{}, false, err
	}
	var rec SessionImportRecord
	return rec, true, json.Unmarshal([]byte(raw), &rec)
}
