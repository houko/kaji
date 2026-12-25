//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentLaunchConfig is the daemon-private part of an agent's creation config. It never travels to clients because MCP server entries can carry credentials in env or headers.
type AgentLaunchConfig struct {
	SystemPrompt    string                              `json:"systemPrompt,omitempty"`
	McpServers      map[string]protocol.McpServerConfig `json:"mcpServers,omitempty"`
	InjectKajiTools bool                                `json:"injectKajiTools,omitempty"`
}

// FinishSubscription records that a caller agent wants to hear when a child agent finishes, errors, needs permission or is closed.
type FinishSubscription struct {
	ID            string `json:"id"`
	CallerAgentID string `json:"callerAgentId"`
	ChildAgentID  string `json:"childAgentId"`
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
	// Remote is set for a child on a connected host, whose ChildAgentID is then the reference <serverId>/<agentId>. The daemon asks that host how the child is doing.
	Remote *RemoteChild `json:"remote,omitempty"`
	// Queued is set while a swarm task waits for room on a host. ChildAgentID is then the ID its worker will get.
	Queued *SwarmTask `json:"queued,omitempty"`
}

// SwarmTask is one part of a swarm's work.
type SwarmTask struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	// Host pins the task to a host by serverId or name.
	Host string `json:"host,omitempty"`
	// Starting means its worker is being created.
	Starting bool `json:"starting,omitempty"`
}

// Swarm is what the workers of one swarm have in common. It lives until the message about all of them is out, so a restarted daemon can start the workers that are still queued.
type Swarm struct {
	// ID is the GroupID of the swarm's finish subscriptions.
	ID            string `json:"id"`
	CallerAgentID string `json:"callerAgentId"`
	// RepoDir is the caller's checkout, and BaseSHA, RemoteURL and Pushed the commit its workers start from.
	RepoDir   string                `json:"repoDir"`
	BaseSHA   string                `json:"baseSha,omitempty"`
	RemoteURL string                `json:"remoteUrl,omitempty"`
	Pushed    bool                  `json:"pushed,omitempty"`
	Config    protocol.AgentConfig  `json:"config"`
	Budget    *protocol.ChildBudget `json:"budget,omitempty"`
	// MaxWorkers caps the workers that run at once; 0 leaves it to the load of the hosts.
	MaxWorkers int `json:"maxWorkers,omitempty"`
	// Canvas means the workers paint on the caller's canvas instead of changing code.
	Canvas bool `json:"canvas,omitempty"`
}

// RemoteChild locates a swarm worker on a connected host and the checkout its commits are brought back to.
type RemoteChild struct {
	ServerID    string `json:"serverId"`
	HostName    string `json:"hostName"`
	AgentID     string `json:"agentId"`
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title,omitempty"`
	// RepoDir is the caller's checkout and BaseSHA the commit the worker started from.
	RepoDir string `json:"repoDir"`
	BaseSHA string `json:"baseSha"`
}

// ParentQuestion is a child agent's open ask_parent question; the child awaits the parent's reply until the question is answered, times out or either agent goes away.
type ParentQuestion struct {
	ID            string `json:"id"`
	AskerAgentID  string `json:"askerAgentId"`
	ParentAgentID string `json:"parentAgentId"`
	Question      string `json:"question"`
	// Deadline is when the asker stops waiting and is told to continue on its own; nil waits indefinitely.
	Deadline  *time.Time `json:"deadline,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (s *Store) migrateOrchestration() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS agent_launch_configs (
	agent_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS finish_subscriptions (
	id TEXT PRIMARY KEY,
	caller_agent_id TEXT NOT NULL,
	child_agent_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS swarms (
	id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS canvases (
	agent_id TEXT PRIMARY KEY,
	data TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS parent_questions (
	id TEXT PRIMARY KEY,
	asker_agent_id TEXT NOT NULL,
	parent_agent_id TEXT NOT NULL,
	data TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
`)
	return err
}

// SaveAgentLaunchConfig persists the private launch config of an agent.
func (s *Store) SaveAgentLaunchConfig(agentID string, cfg AgentLaunchConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO agent_launch_configs(agent_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(agent_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, agentID, string(b), time.Now().UTC().UnixNano())
	return err
}

// GetAgentLaunchConfig loads the private launch config of an agent.
func (s *Store) GetAgentLaunchConfig(agentID string) (AgentLaunchConfig, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM agent_launch_configs WHERE agent_id = ?`, agentID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentLaunchConfig{}, false, nil
	}
	if err != nil {
		return AgentLaunchConfig{}, false, err
	}
	var cfg AgentLaunchConfig
	return cfg, true, json.Unmarshal([]byte(raw), &cfg)
}

// DeleteAgentLaunchConfig removes the private launch config of a deleted agent.
func (s *Store) DeleteAgentLaunchConfig(agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM agent_launch_configs WHERE agent_id = ?`, agentID)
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
		INSERT INTO finish_subscriptions(id, caller_agent_id, child_agent_id, data, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET caller_agent_id=excluded.caller_agent_id, child_agent_id=excluded.child_agent_id, data=excluded.data, updated_at=excluded.updated_at
	`, sub.ID, sub.CallerAgentID, sub.ChildAgentID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListFinishSubscriptions returns every persisted finish subscription.
func (s *Store) ListFinishSubscriptions() ([]FinishSubscription, error) {
	rows, err := s.db.Query(`SELECT data FROM finish_subscriptions ORDER BY updated_at ASC`)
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
	rows, err := s.db.Query(`SELECT data FROM swarms ORDER BY rowid`)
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

// SaveCanvas inserts or replaces the picture on an agent's canvas.
func (s *Store) SaveCanvas(agentID string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO canvases(agent_id, data) VALUES (?, ?) ON CONFLICT(agent_id) DO UPDATE SET data=excluded.data`, agentID, string(data))
	return err
}

// LoadCanvas returns the picture on an agent's canvas, nil when it has none.
func (s *Store) LoadCanvas(agentID string) ([]byte, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM canvases WHERE agent_id = ?`, agentID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(raw), err
}

// DeleteCanvas removes the canvas of a deleted agent.
func (s *Store) DeleteCanvas(agentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM canvases WHERE agent_id = ?`, agentID)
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
		INSERT INTO parent_questions(id, asker_agent_id, parent_agent_id, data, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET asker_agent_id=excluded.asker_agent_id, parent_agent_id=excluded.parent_agent_id, data=excluded.data, updated_at=excluded.updated_at
	`, q.ID, q.AskerAgentID, q.ParentAgentID, string(b), time.Now().UTC().UnixNano())
	return err
}

// ListParentQuestions returns every open ask_parent question, oldest first.
func (s *Store) ListParentQuestions() ([]ParentQuestion, error) {
	rows, err := s.db.Query(`SELECT data FROM parent_questions ORDER BY updated_at ASC`)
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
