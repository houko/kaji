//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Agent moves keep both ends in the store: the moves this daemon sends (one AgentMoveSnapshot each) and the imports it received, keyed by copy id so an import that arrives again returns its first result.
const agentMovesSchema = `
CREATE TABLE IF NOT EXISTS agent_moves (
	id TEXT PRIMARY KEY,
	agent_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_moves_updated ON agent_moves(updated_at DESC);
CREATE TABLE IF NOT EXISTS agent_imports (
	copy_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// Agent import states.
const (
	AgentImportRunning = "importing"
	AgentImportDone    = "done"
	AgentImportFailed  = "failed"
)

// AgentImportRecord is one import this daemon received for a copy id.
type AgentImportRecord struct {
	CopyID string                      `json:"copyId"`
	Status string                      `json:"status"`
	Result *protocol.AgentImportResult `json:"result,omitempty"`
	Error  string                      `json:"error,omitempty"`
}

func (s *Store) migrateAgentMoves() error {
	_, err := s.db.Exec(agentMovesSchema)
	return err
}

// SaveAgentMove inserts or replaces one outgoing move.
func (s *Store) SaveAgentMove(m protocol.AgentMoveSnapshot) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO agent_moves(id, agent_id, data, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, m.ID, m.AgentID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListAgentMoves returns the newest outgoing moves first, at most limit of them.
func (s *Store) ListAgentMoves(limit int) ([]protocol.AgentMoveSnapshot, error) {
	rows, err := s.roDB().Query(`SELECT data FROM agent_moves ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.AgentMoveSnapshot
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m protocol.AgentMoveSnapshot
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveAgentImport inserts or replaces the import record of a copy id.
func (s *Store) SaveAgentImport(rec AgentImportRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO agent_imports(copy_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(copy_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, rec.CopyID, string(b), time.Now().UTC().UnixNano())
	return err
}

// GetAgentImport loads the import record of a copy id.
func (s *Store) GetAgentImport(copyID string) (AgentImportRecord, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM agent_imports WHERE copy_id = ?`, copyID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentImportRecord{}, false, nil
	}
	if err != nil {
		return AgentImportRecord{}, false, err
	}
	var rec AgentImportRecord
	return rec, true, json.Unmarshal([]byte(raw), &rec)
}
