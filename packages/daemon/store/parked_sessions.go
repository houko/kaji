//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ParkedSession is a provider's native session that a session switched away from. Switching the session back to that provider resumes it instead of starting over.
type ParkedSession struct {
	Provider    string
	Persistence protocol.SessionPersistenceHandle
	// ParkedSeq is the last timeline sequence the session saw; rows after it are what the session missed while parked.
	ParkedSeq int64
	ParkedAt  time.Time
}

// migrateParkedSessions creates the per-session, per-provider table of parked native sessions.
func (s *Store) migrateParkedSessions() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS session_parked_sessions (
	session_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	parked_seq INTEGER NOT NULL,
	parked_at INTEGER NOT NULL,
	persistence_json TEXT NOT NULL,
	PRIMARY KEY (session_id, provider)
);
`)
	return err
}

// ParkSession stores p as sessionID's parked session for p.Provider, replacing an earlier one.
func (s *Store) ParkSession(sessionID string, p ParkedSession) error {
	b, err := json.Marshal(p.Persistence)
	if err != nil {
		return err
	}
	if p.ParkedAt.IsZero() {
		p.ParkedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO session_parked_sessions(session_id, provider, parked_seq, parked_at, persistence_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(session_id, provider) DO UPDATE SET parked_seq=excluded.parked_seq, parked_at=excluded.parked_at, persistence_json=excluded.persistence_json
	`, sessionID, p.Provider, p.ParkedSeq, p.ParkedAt.UnixNano(), string(b))
	return err
}

// TakeParkedSession removes and returns sessionID's parked session for provider; ok is false when there is none.
func (s *Store) TakeParkedSession(sessionID, provider string) (ParkedSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		seq, ts int64
		raw     string
	)
	err := s.db.QueryRow(`SELECT parked_seq, parked_at, persistence_json FROM session_parked_sessions WHERE session_id = ? AND provider = ?`, sessionID, provider).Scan(&seq, &ts, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ParkedSession{}, false, nil
	}
	if err != nil {
		return ParkedSession{}, false, err
	}
	p := ParkedSession{Provider: provider, ParkedSeq: seq, ParkedAt: time.Unix(0, ts).UTC()}
	if err := json.Unmarshal([]byte(raw), &p.Persistence); err != nil {
		return ParkedSession{}, false, err
	}
	if _, err := s.db.Exec(`DELETE FROM session_parked_sessions WHERE session_id = ? AND provider = ?`, sessionID, provider); err != nil {
		return ParkedSession{}, false, err
	}
	return p, true, nil
}

// DiscardParkedSessionsAfter drops sessionID's parked sessions that saw timeline rows after seq, because a rewind removed those rows and the sessions still remember them.
func (s *Store) DiscardParkedSessionsAfter(sessionID string, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM session_parked_sessions WHERE session_id = ? AND parked_seq > ?`, sessionID, seq)
	return err
}
