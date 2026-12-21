//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const agentPRRefsSchema = `
CREATE TABLE IF NOT EXISTS agent_pr_refs (
	agent_id TEXT NOT NULL,
	url TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (agent_id, url)
);
CREATE INDEX IF NOT EXISTS idx_agent_pr_refs_url ON agent_pr_refs(url);
`

func (s *Store) migrateAgentPRRefs() error {
	_, err := s.db.Exec(agentPRRefsSchema)
	return err
}

// SaveAgentPRRef inserts or replaces one change request linked to an agent.
func (s *Store) SaveAgentPRRef(ref protocol.AgentPRRef) error {
	b, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO agent_pr_refs(agent_id, url, data, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(agent_id, url) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, ref.AgentID, ref.URL, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListAgentPRRefs returns the change requests linked to agentID in the order they were first seen, or every agent's when agentID is empty.
func (s *Store) ListAgentPRRefs(agentID string) ([]protocol.AgentPRRef, error) {
	query, args := `SELECT data FROM agent_pr_refs`, []any{}
	if agentID != "" {
		query += ` WHERE agent_id = ?`
		args = append(args, agentID)
	}
	return s.scanAgentPRRefs(query+` ORDER BY rowid ASC`, args...)
}

// ListAgentPRRefsByURL returns every agent's link to one change request.
func (s *Store) ListAgentPRRefsByURL(url string) ([]protocol.AgentPRRef, error) {
	return s.scanAgentPRRefs(`SELECT data FROM agent_pr_refs WHERE url = ? ORDER BY rowid ASC`, url)
}

func (s *Store) scanAgentPRRefs(query string, args ...any) ([]protocol.AgentPRRef, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.AgentPRRef
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ref protocol.AgentPRRef
		if err := json.Unmarshal([]byte(raw), &ref); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// DeleteAgentPRRefs drops every change request link of an agent.
func (s *Store) DeleteAgentPRRefs(agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM agent_pr_refs WHERE agent_id = ?`, agentID)
	return err
}
