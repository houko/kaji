//go:build !js

package store

import (
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Decided arenas: who took part and whose work was kept.
const arenaSchema = `
CREATE TABLE IF NOT EXISTS arena_results (
	group_id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	decided_at INTEGER NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_arena_results_project ON arena_results(project_id, decided_at);
`

// maxArenaResults bounds the results the standings are counted from, so that they follow how the agents do lately.
const maxArenaResults = 500

func (s *Store) migrateArena() error {
	_, err := s.db.Exec(arenaSchema)
	return err
}

// SaveArenaResult records a decided arena, in place of an earlier record of the same one.
func (s *Store) SaveArenaResult(r protocol.ArenaResult) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`INSERT INTO arena_results(group_id, project_id, decided_at, data) VALUES (?, ?, ?, ?) ON CONFLICT(group_id) DO UPDATE SET decided_at = excluded.decided_at, data = excluded.data`, r.GroupID, r.ProjectID, r.DecidedAt.UnixNano(), string(b))
	return err
}

// ArenaResults returns the latest decided arenas of a project, or of all projects with an empty id, newest first.
func (s *Store) ArenaResults(projectID string) ([]protocol.ArenaResult, error) {
	rows, err := s.roDB().Query(`SELECT data FROM arena_results WHERE ? = '' OR project_id = ? ORDER BY decided_at DESC LIMIT ?`, projectID, projectID, maxArenaResults)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ArenaResult
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.ArenaResult
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
