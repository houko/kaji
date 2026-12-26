//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspace mirrors this daemon runs into local checkouts, one row each, so live mirrors resume after a restart.
const mirrorsSchema = `
CREATE TABLE IF NOT EXISTS mirrors (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// MirrorRecord is one mirror with the hash of the checkout's working state right after its last apply, which tells a user's edits apart from the mirror's own.
type MirrorRecord struct {
	Mirror     protocol.MirrorSnapshot `json:"mirror"`
	StatusHash string                  `json:"statusHash,omitempty"`
}

func (s *Store) migrateMirrors() error {
	_, err := s.db.Exec(mirrorsSchema)
	return err
}

// SaveMirror inserts or replaces one mirror.
func (s *Store) SaveMirror(rec MirrorRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO mirrors(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, rec.Mirror.ID, string(b), time.Now().UTC().UnixNano())
	return err
}

// DeleteMirror removes a stopped mirror.
func (s *Store) DeleteMirror(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM mirrors WHERE id = ?`, id)
	return err
}

// ListMirrors returns every mirror, oldest first.
func (s *Store) ListMirrors() ([]MirrorRecord, error) {
	rows, err := s.roDB().Query(`SELECT data FROM mirrors ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MirrorRecord
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var rec MirrorRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
