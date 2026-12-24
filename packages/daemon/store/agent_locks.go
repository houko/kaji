//go:build !js

package store

import "time"

func (s *Store) migrateAgentLocks() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_locks (
	key TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`)
	return err
}

// SaveAgentLock inserts or replaces a held lock (JSON owned by locks.Table).
func (s *Store) SaveAgentLock(key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO agent_locks(key, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, key, string(data), time.Now().UTC().UnixNano())
	return err
}

// DeleteAgentLock forgets a lock nobody holds.
func (s *Store) DeleteAgentLock(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM agent_locks WHERE key = ?`, key)
	return err
}

// ListAgentLocks returns every saved lock by key.
func (s *Store) ListAgentLocks() (map[string][]byte, error) {
	rows, err := s.db.Query(`SELECT key, data FROM agent_locks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]byte)
	for rows.Next() {
		var key, data string
		if err := rows.Scan(&key, &data); err != nil {
			return nil, err
		}
		out[key] = []byte(data)
	}
	return out, rows.Err()
}
