//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ParkedSession is a provider's native session that an agent switched away from. Switching the agent back to that provider resumes it instead of starting over.
type ParkedSession struct {
	Provider    string
	Persistence protocol.AgentPersistenceHandle
	// ParkedSeq is the last timeline sequence the session saw; rows after it are what the session missed while parked.
	ParkedSeq int64
	ParkedAt  time.Time
}

// migrateParkedSessions creates the per-agent, per-provider table of parked native sessions.
func (s *Store) migrateParkedSessions() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_parked_sessions (
	agent_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	parked_seq INTEGER NOT NULL,
	parked_at INTEGER NOT NULL,
	persistence_json TEXT NOT NULL,
	PRIMARY KEY (agent_id, provider)
);
`)
	return err
}

// ParkSession stores p as agentID's parked session for p.Provider, replacing an earlier one.
func (s *Store) ParkSession(agentID string, p ParkedSession) error {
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
		INSERT INTO agent_parked_sessions(agent_id, provider, parked_seq, parked_at, persistence_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(agent_id, provider) DO UPDATE SET parked_seq=excluded.parked_seq, parked_at=excluded.parked_at, persistence_json=excluded.persistence_json
	`, agentID, p.Provider, p.ParkedSeq, p.ParkedAt.UnixNano(), string(b))
	return err
}

// TakeParkedSession removes and returns agentID's parked session for provider; ok is false when there is none.
func (s *Store) TakeParkedSession(agentID, provider string) (ParkedSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var (
		seq, ts int64
		raw     string
	)
	err := s.db.QueryRow(`SELECT parked_seq, parked_at, persistence_json FROM agent_parked_sessions WHERE agent_id = ? AND provider = ?`, agentID, provider).Scan(&seq, &ts, &raw)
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
	if _, err := s.db.Exec(`DELETE FROM agent_parked_sessions WHERE agent_id = ? AND provider = ?`, agentID, provider); err != nil {
		return ParkedSession{}, false, err
	}
	return p, true, nil
}

// DiscardParkedSessionsAfter drops agentID's parked sessions that saw timeline rows after seq, because a rewind removed those rows and the sessions still remember them.
func (s *Store) DiscardParkedSessionsAfter(agentID string, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM agent_parked_sessions WHERE agent_id = ? AND parked_seq > ?`, agentID, seq)
	return err
}
