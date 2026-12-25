//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const savedPromptsSchema = `
CREATE TABLE IF NOT EXISTS saved_prompts (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

func (s *Store) migrateSavedPrompts() error {
	_, err := s.db.Exec(savedPromptsSchema)
	return err
}

// SaveSavedPrompt stores a daemon-scope prompt, replacing the one with the same name and keeping its ID; a new prompt gets an ID, and every save sets UpdatedAt.
func (s *Store) SaveSavedPrompt(p protocol.SavedPrompt) (protocol.SavedPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.db.QueryRow(`SELECT id FROM saved_prompts WHERE name = ?`, p.Name).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = uuid.NewString()
	case err != nil:
		return p, err
	}
	p.ID = id
	p.Scope = protocol.PromptScopeDaemon
	p.Source = ""
	// Shadowing is resolved on each list, never stored.
	p.Shadows = nil
	p.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.db.Exec(`
		INSERT INTO saved_prompts(id, name, data, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at
	`, p.ID, p.Name, string(b), p.UpdatedAt.UnixNano())
	return p, err
}

// ListSavedPrompts returns the daemon-scope prompts sorted by name.
func (s *Store) ListSavedPrompts() ([]protocol.SavedPrompt, error) {
	rows, err := s.roDB().Query(`SELECT data FROM saved_prompts ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.SavedPrompt
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p protocol.SavedPrompt
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteSavedPrompt deletes the daemon-scope prompt named name and reports whether there was one.
func (s *Store) DeleteSavedPrompt(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM saved_prompts WHERE name = ?`, name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
