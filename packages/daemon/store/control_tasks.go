//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"slices"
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
	pb, b, err := encodePooledJSON(&t)
	if err != nil {
		return err
	}
	defer putPooledJSON(pb)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stmts != nil && s.stmts.upsertControlTask != nil {
		_, err = s.stmts.upsertControlTask.Exec(t.Key, bytesToString(b), time.Now().UnixNano())
	} else {
		_, err = s.db.Exec(`
			INSERT INTO control_tasks(key, data, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
		`, t.Key, bytesToString(b), time.Now().UnixNano())
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateControlTasks()
	}
	return err
}

func (s *Store) DeleteControlTask(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var err error
	if s.stmts != nil && s.stmts.deleteControlTask != nil {
		_, err = s.stmts.deleteControlTask.Exec(key)
	} else {
		_, err = s.db.Exec(`DELETE FROM control_tasks WHERE key = ?`, key)
	}
	if err == nil && s.cache != nil {
		s.cache.invalidateControlTasks()
	}
	return err
}

func (s *Store) ListControlTasks() ([]ControlTask, error) {
	var cacheGen uint64
	if s.cache != nil {
		if entries, hit, gen := s.cache.getControlTasks(); hit {
			if len(entries) == 0 {
				return nil, nil
			}
			out := make([]ControlTask, len(entries))
			for i, e := range entries {
				if e.hasRaw {
					if err := json.Unmarshal(e.raw, &out[i]); err != nil {
						return nil, err
					}
				} else {
					out[i] = cloneFlatControlTask(e.task)
				}
			}
			return out, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		rows *sql.Rows
		err  error
	)
	if s.stmts != nil && s.stmts.listControlTasks != nil {
		rows, err = s.stmts.listControlTasks.Query()
	} else {
		rows, err = s.roDB().Query(`SELECT data FROM control_tasks`)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ControlTask
	var cached []cachedControlTask
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var t ControlTask
		if err := json.Unmarshal(stringBytes(data), &t); err != nil {
			return nil, err
		}
		out = append(out, t)
		if s.cache != nil {
			if t.Pending == nil {
				cached = append(cached, cachedControlTask{task: cloneFlatControlTask(t)})
			} else {
				cached = append(cached, cachedControlTask{raw: slices.Clone(stringBytes(data)), hasRaw: true})
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setControlTasks(cacheGen, cached)
	}
	return out, nil
}
