//go:build !js

package store

import "time"

func (s *Store) migrateSessionLocks() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS session_locks (
	key TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`)
	return err
}

// SaveSessionLock inserts or replaces a held lock (JSON owned by locks.Table).
func (s *Store) SaveSessionLock(key string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO session_locks(key, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, key, string(data), time.Now().UTC().UnixNano())
	return err
}

// DeleteSessionLock forgets a lock nobody holds.
func (s *Store) DeleteSessionLock(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM session_locks WHERE key = ?`, key)
	return err
}

// ListSessionLocks returns every saved lock by key.
func (s *Store) ListSessionLocks() (map[string][]byte, error) {
	rows, err := s.roDB().Query(`SELECT key, data FROM session_locks`)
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
