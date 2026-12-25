//go:build !js

package store

import (
	"encoding/json"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tasks registered with this daemon as a control center, one row each. They outlive their sessions, so that a key stays taken when an archived session is restored.
const controlTasksSchema = `
CREATE TABLE IF NOT EXISTS control_tasks (
	key TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`

// ControlTask is a registered task. ServerID and SessionID name the session it is bound to; they are empty until its first session exists.
type ControlTask struct {
	Key          string     `json:"key"`
	Title        string     `json:"title,omitempty"`
	ServerID     string     `json:"serverId,omitempty"`
	HostName     string     `json:"hostName,omitempty"`
	SessionID    string     `json:"sessionId,omitempty"`
	State        string     `json:"state,omitempty"`
	RegisteredAt time.Time  `json:"registeredAt"`
	ETA          *time.Time `json:"eta,omitempty"`
	// Pending is the creation of a session that has not reported its outcome.
	Pending *ControlTaskCreation `json:"pending,omitempty"`
}

// ControlTaskCreation is what it takes to repeat a creation under its key. The request is kept as it was first sent, because a key stands for one request.
type ControlTaskCreation struct {
	Request   protocol.CreateWorkspaceRequest `json:"request"`
	CreatedBy protocol.WorkspaceProvenance    `json:"createdBy,omitempty"`
	Title     string                          `json:"title,omitempty"`
	ETA       *time.Time                      `json:"eta,omitempty"`
}

func (s *Store) migrateControlTasks() error {
	_, err := s.db.Exec(controlTasksSchema)
	return err
}

// SaveControlTask inserts or replaces one task.
func (s *Store) SaveControlTask(t ControlTask) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO control_tasks(key, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, t.Key, string(b), time.Now().UnixNano())
	return err
}

func (s *Store) DeleteControlTask(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM control_tasks WHERE key = ?`, key)
	return err
}

func (s *Store) ListControlTasks() ([]ControlTask, error) {
	rows, err := s.roDB().Query(`SELECT data FROM control_tasks`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ControlTask
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var t ControlTask
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
