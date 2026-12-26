//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionLaunchConfig is the daemon-private part of a session's creation config. It never travels to clients because MCP server entries can carry credentials in env or headers.
type SessionLaunchConfig struct {
	SystemPrompt    string                              `json:"systemPrompt,omitempty"`
	McpServers      map[string]protocol.McpServerConfig `json:"mcpServers,omitempty"`
	InjectKajiTools bool                                `json:"injectKajiTools,omitempty"`
}

// FinishSubscription records that a caller session wants to hear when a child session finishes, errors, needs permission or is closed.
type FinishSubscription struct {
	ID              string `json:"id"`
	CallerSessionID string `json:"callerSessionId"`
	ChildSessionID  string `json:"childSessionId"`
	// FollowingSince is set once the child ended a turn with queued work; the subscription then follows it until it settles or the follow limit passes.
	FollowingSince *time.Time `json:"followingSince,omitempty"`
	// ReportedTurnID is the child's turn that already messaged the caller directly, so its end needs no notice.
	ReportedTurnID string `json:"reportedTurnId,omitempty"`
	// GroupID joins the subscriptions of one caller that are reported together once every one of them is Done; Report is what the message will say about this child.
	GroupID   string    `json:"groupId,omitempty"`
	Done      bool      `json:"done,omitempty"`
	Report    string    `json:"report,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Branch is the branch a swarm worker commits its work to; the report about its end names it.
	Branch string `json:"branch,omitempty"`
	// Remote is set for a child on a connected host, whose ChildSessionID is then the reference <serverId>/<sessionId>. The daemon asks that host how the child is doing.
	Remote *RemoteChild `json:"remote,omitempty"`
	// Queued is set while a swarm task waits for room on a host. ChildSessionID is then the ID its worker will get.
	Queued *SwarmTask `json:"queued,omitempty"`
	// Task is the task of a swarm worker for as long as it is not done, so a worker that failed or was paused can go back to the queue.
	Task *SwarmTask `json:"task,omitempty"`
	// Retries counts how often the worker failed and went on.
	Retries int `json:"retries,omitempty"`
	// StartedAt is when the worker last began or went on, and Pausing when it was told to stop for a task of higher priority; the end of its turn clears Pausing.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	Pausing   *time.Time `json:"pausing,omitempty"`
	// Earlier says where work of an attempt that was given up may be left.
	Earlier string `json:"earlier,omitempty"`
	// CostUSD is what a swarm worker cost, as last heard from its host or when it ended, and EarlierCostUSD what the attempts before it cost.
	CostUSD        float64 `json:"costUsd,omitempty"`
	EarlierCostUSD float64 `json:"earlierCostUsd,omitempty"`
}

// SwarmTask is one part of a swarm's work.
type SwarmTask struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	// Host pins the task to a host by serverId or name.
	Host string `json:"host,omitempty"`
	// Starting means its worker is being created.
	Starting bool `json:"starting,omitempty"`
	// HostRules and Requests narrow down the hosts it can go to.
	protocol.HostRules
	Requests protocol.WorkRequests `json:"requests,omitzero"`
	// Priority orders the queue, highest first. Preempt lets the task pause a worker of lower priority when no host has room.
	Priority int  `json:"priority,omitempty"`
	Preempt  bool `json:"preempt,omitempty"`
	// Resume means its worker exists already, on the host and branch of the subscription, and goes on there.
	Resume bool `json:"resume,omitempty"`
	// NotBefore holds a task back after its worker failed.
	NotBefore *time.Time `json:"notBefore,omitempty"`
	// Waiting says why the task has no worker at work, as last looked at.
	Waiting string `json:"waiting,omitempty"`
}

// Swarm is what the workers of one swarm have in common. It lives until the message about all of them is out, so a restarted daemon can start the workers that are still queued.
type Swarm struct {
	// ID is the GroupID of the swarm's finish subscriptions.
	ID              string `json:"id"`
	CallerSessionID string `json:"callerSessionId"`
	// RepoDir is the caller's checkout, and BaseSHA, RemoteURL and Pushed the commit its workers start from.
	RepoDir   string                 `json:"repoDir"`
	BaseSHA   string                 `json:"baseSha,omitempty"`
	RemoteURL string                 `json:"remoteUrl,omitempty"`
	Pushed    bool                   `json:"pushed,omitempty"`
	Config    protocol.SessionConfig `json:"config"`
	Budget    *protocol.ChildBudget  `json:"budget,omitempty"`
	// MaxWorkers caps the workers that run at once; 0 leaves it to the load of the hosts.
	MaxWorkers int `json:"maxWorkers,omitempty"`
	// Canvas means the workers paint on the caller's canvas instead of changing code.
	Canvas bool `json:"canvas,omitempty"`
	// Retries is how often a worker that failed goes on; nil means protocol.DefaultSwarmRetries.
	Retries *int `json:"retries,omitempty"`
	// MaxCostUSD and MaxMinutes are lower limits its lead asked for; 0 leaves it to the user's settings.
	MaxCostUSD float64 `json:"maxCostUsd,omitempty"`
	MaxMinutes int     `json:"maxMinutes,omitempty"`
	// Worked is how long a worker of it was at work.
	Worked time.Duration `json:"worked,omitempty"`
	// Stop is the limit that ended it, at StoppedAt.
	Stop      *protocol.TurnLimit `json:"stop,omitempty"`
	StoppedAt *time.Time          `json:"stoppedAt,omitempty"`
}

// RemoteChild locates a swarm worker on a connected host and the checkout its commits are brought back to.
type RemoteChild struct {
	ServerID    string `json:"serverId"`
	HostName    string `json:"hostName"`
	SessionID   string `json:"sessionId"`
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title,omitempty"`
	// RepoDir is the caller's checkout and BaseSHA the commit the worker started from.
	RepoDir string `json:"repoDir"`
	BaseSHA string `json:"baseSha"`
}

// ParentQuestion is a child session's open ask_parent question; the child awaits the parent's reply until the question is answered, times out or either session goes away.
type ParentQuestion struct {
	ID              string `json:"id"`
	AskerSessionID  string `json:"askerSessionId"`
	ParentSessionID string `json:"parentSessionId"`
	Question        string `json:"question"`
	// Deadline is when the asker stops waiting and is told to continue on its own; nil waits indefinitely.
	Deadline  *time.Time `json:"deadline,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (s *Store) migrateOrchestration() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS session_launch_configs (
	session_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS finish_subscriptions (
	id TEXT PRIMARY KEY,
	caller_session_id TEXT NOT NULL,
	child_session_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS swarms (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS swarm_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	swarm_id TEXT NOT NULL,
	caller_session_id TEXT NOT NULL,
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS swarm_events_swarm ON swarm_events(swarm_id, id);
CREATE INDEX IF NOT EXISTS swarm_events_caller ON swarm_events(caller_session_id, id);

CREATE TABLE IF NOT EXISTS canvases (
	session_id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS parent_questions (
	id TEXT PRIMARY KEY,
	asker_session_id TEXT NOT NULL,
	parent_session_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`)
	return err
}

// SaveSessionLaunchConfig persists the private launch config of a session.
func (s *Store) SaveSessionLaunchConfig(sessionID string, cfg SessionLaunchConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO session_launch_configs(session_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, sessionID, string(b), time.Now().UTC().UnixNano())
	return err
}

// GetSessionLaunchConfig loads the private launch config of a session.
func (s *Store) GetSessionLaunchConfig(sessionID string) (SessionLaunchConfig, bool, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM session_launch_configs WHERE session_id = ?`, sessionID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionLaunchConfig{}, false, nil
	}
	if err != nil {
		return SessionLaunchConfig{}, false, err
	}
	var cfg SessionLaunchConfig
	return cfg, true, json.Unmarshal([]byte(raw), &cfg)
}

// DeleteSessionLaunchConfig removes the private launch config of a deleted session.
func (s *Store) DeleteSessionLaunchConfig(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM session_launch_configs WHERE session_id = ?`, sessionID)
	return err
}

// SaveFinishSubscription inserts or replaces a finish subscription.
func (s *Store) SaveFinishSubscription(sub FinishSubscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO finish_subscriptions(id, caller_session_id, child_session_id, data, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET caller_session_id=excluded.caller_session_id, child_session_id=excluded.child_session_id, data=excluded.data, updated_at=excluded.updated_at
	`, sub.ID, sub.CallerSessionID, sub.ChildSessionID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListFinishSubscriptions returns every persisted finish subscription.
func (s *Store) ListFinishSubscriptions() ([]FinishSubscription, error) {
	rows, err := s.roDB().Query(`SELECT data FROM finish_subscriptions ORDER BY updated_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FinishSubscription
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var sub FinishSubscription
		if err := json.Unmarshal([]byte(raw), &sub); err != nil {
			continue
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// DeleteFinishSubscription removes one finish subscription.
func (s *Store) DeleteFinishSubscription(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM finish_subscriptions WHERE id = ?`, id)
	return err
}

// SaveSwarm inserts or replaces a swarm.
func (s *Store) SaveSwarm(sw Swarm) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(sw)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO swarms(id, data) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, sw.ID, string(b))
	return err
}

// ListSwarms returns every swarm whose results are not out yet.
func (s *Store) ListSwarms() ([]Swarm, error) {
	rows, err := s.roDB().Query(`SELECT data FROM swarms ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Swarm
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var sw Swarm
		if err := json.Unmarshal([]byte(raw), &sw); err != nil {
			continue
		}
		out = append(out, sw)
	}
	return out, rows.Err()
}

// DeleteSwarm forgets a swarm.
func (s *Store) DeleteSwarm(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM swarms WHERE id = ?`, id)
	return err
}

// SaveCanvas inserts or replaces the picture on a session's canvas.
func (s *Store) SaveCanvas(sessionID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO canvases(session_id, data) VALUES (?, ?) ON CONFLICT(session_id) DO UPDATE SET data=excluded.data`, sessionID, string(data))
	return err
}

// LoadCanvas returns the picture on a session's canvas, nil when it has none.
func (s *Store) LoadCanvas(sessionID string) ([]byte, error) {
	var raw string
	err := s.roDB().QueryRow(`SELECT data FROM canvases WHERE session_id = ?`, sessionID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(raw), err
}

// DeleteCanvas removes the canvas of a deleted session.
func (s *Store) DeleteCanvas(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM canvases WHERE session_id = ?`, sessionID)
	return err
}

// SaveParentQuestion inserts or replaces an open ask_parent question.
func (s *Store) SaveParentQuestion(q ParentQuestion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO parent_questions(id, asker_session_id, parent_session_id, data, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET asker_session_id=excluded.asker_session_id, parent_session_id=excluded.parent_session_id, data=excluded.data, updated_at=excluded.updated_at
	`, q.ID, q.AskerSessionID, q.ParentSessionID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListParentQuestions returns every open ask_parent question, oldest first.
func (s *Store) ListParentQuestions() ([]ParentQuestion, error) {
	rows, err := s.roDB().Query(`SELECT data FROM parent_questions ORDER BY updated_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ParentQuestion
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var q ParentQuestion
		if err := json.Unmarshal([]byte(raw), &q); err != nil {
			continue
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// DeleteParentQuestion removes an answered, timed-out or orphaned question.
func (s *Store) DeleteParentQuestion(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM parent_questions WHERE id = ?`, id)
	return err
}
