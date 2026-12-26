//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const sessionPRRefsSchema = `
CREATE TABLE IF NOT EXISTS session_pr_refs (
	session_id TEXT NOT NULL,
	url TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (session_id, url)
);
CREATE INDEX IF NOT EXISTS idx_session_pr_refs_url ON session_pr_refs(url);
`

func (s *Store) migrateSessionPRRefs() error {
	_, err := s.db.Exec(sessionPRRefsSchema)
	return err
}

// SaveSessionPRRef inserts or replaces one change request linked to a session.
func (s *Store) SaveSessionPRRef(ref protocol.SessionPRRef) error {
	b, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO session_pr_refs(session_id, url, data, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(session_id, url) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, ref.SessionID, ref.URL, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListSessionPRRefs returns the change requests linked to sessionID in the order they were first seen, or every session's when sessionID is empty.
func (s *Store) ListSessionPRRefs(sessionID string) ([]protocol.SessionPRRef, error) {
	query, args := `SELECT data FROM session_pr_refs`, []any{}
	if sessionID != "" {
		query += ` WHERE session_id = ?`
		args = append(args, sessionID)
	}
	return s.scanSessionPRRefs(query+` ORDER BY rowid ASC`, args...)
}

// ListSessionPRRefsByURL returns every session's link to one change request.
func (s *Store) ListSessionPRRefsByURL(url string) ([]protocol.SessionPRRef, error) {
	return s.scanSessionPRRefs(`SELECT data FROM session_pr_refs WHERE url = ? ORDER BY rowid ASC`, url)
}

func (s *Store) scanSessionPRRefs(query string, args ...any) ([]protocol.SessionPRRef, error) {
	rows, err := s.roDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SessionPRRef
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ref protocol.SessionPRRef
		if err := json.Unmarshal([]byte(raw), &ref); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// DeleteSessionPRRefs drops every change request link of a session.
func (s *Store) DeleteSessionPRRefs(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM session_pr_refs WHERE session_id = ?`, sessionID)
	return err
}
