//go:build !js

package store

import "time"

// A prepare_restart hold keeps the prompts that arrive meanwhile in their sessions' queues. The sessions holding such prompts are recorded here, so the daemon that comes up after the restart (or the same daemon when the hold is released) starts them.
const restartHoldSchema = `
CREATE TABLE IF NOT EXISTS restart_held_sessions (
	session_id TEXT PRIMARY KEY,
	held_at INTEGER NOT NULL
);
`

func (s *Store) migrateRestartHold() error {
	_, err := s.db.Exec(restartHoldSchema)
	return err
}

// AddRestartHeldSession records that sessionID holds queued prompts for the end of a restart hold.
func (s *Store) AddRestartHeldSession(sessionID string) error {
	// Serialized with TakeRestartHeldSessions, so a record added between its read and its delete is not lost.
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO restart_held_sessions(session_id, held_at) VALUES (?, ?) ON CONFLICT(session_id) DO NOTHING`, sessionID, time.Now().UTC().UnixNano())
	return err
}

// TakeRestartHeldSessions returns the recorded sessions, oldest first, and forgets them.
func (s *Store) TakeRestartHeldSessions() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.roDB().Query(`SELECT session_id FROM restart_held_sessions ORDER BY held_at`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`DELETE FROM restart_held_sessions`)
	return ids, err
}
