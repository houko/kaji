//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// --- Full-Text Chat Search ---

func (s *Store) SearchTimeline(query, workspaceID string, limit int) ([]protocol.ChatSearchMatch, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	like := "%" + strings.ToLower(q) + "%"
	var (
		rows *sql.Rows
		err  error
	)
	if workspaceID != "" {
		rows, err = s.db.Query(`
			SELECT t.agent_id, a.data, t.seq, t.ts, t.item_json
			FROM timeline_rows t
			JOIN agents a ON a.id = t.agent_id
			WHERE t.retired = 0 AND a.workspace_id = ? AND LOWER(t.item_json) LIKE ?
			ORDER BY t.ts DESC
			LIMIT ?
		`, workspaceID, like, limit)
	} else {
		rows, err = s.db.Query(`
			SELECT t.agent_id, a.data, t.seq, t.ts, t.item_json
			FROM timeline_rows t
			JOIN agents a ON a.id = t.agent_id
			WHERE t.retired = 0 AND LOWER(t.item_json) LIKE ?
			ORDER BY t.ts DESC
			LIMIT ?
		`, like, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []protocol.ChatSearchMatch
	lowQ := strings.ToLower(q)
	for rows.Next() {
		var agentID, agentRaw, itemRaw string
		var seq, ts int64
		if err := rows.Scan(&agentID, &agentRaw, &seq, &ts, &itemRaw); err != nil {
			continue
		}
		var ag protocol.AgentSnapshot
		var item protocol.TimelineItem
		if json.Unmarshal([]byte(agentRaw), &ag) != nil || json.Unmarshal([]byte(itemRaw), &item) != nil {
			continue
		}
		haystack := item.Text
		if haystack == "" && item.Detail != nil {
			haystack = item.Detail.Command + " " + item.Detail.Output + " " + item.Detail.FilePath
		}
		if !strings.Contains(strings.ToLower(haystack), lowQ) {
			continue
		}
		out = append(out, protocol.ChatSearchMatch{
			AgentID:     agentID,
			AgentTitle:  ag.Title,
			WorkspaceID: ag.WorkspaceID,
			Provider:    ag.Provider,
			Sequence:    seq,
			ItemType:    string(item.Type),
			Snippet:     extractSearchSnippet(haystack, lowQ, 140),
			Timestamp:   time.Unix(0, ts).UTC(),
		})
	}
	return out, rows.Err()
}

func extractSearchSnippet(text, lowQuery string, maxLen int) string {
	clean := strings.Join(strings.Fields(text), " ")
	if len(clean) <= maxLen {
		return clean
	}
	idx := strings.Index(strings.ToLower(clean), lowQuery)
	if idx < 0 {
		return clean[:maxLen] + "…"
	}
	start := idx - maxLen/3
	if start < 0 {
		start = 0
	}
	end := start + maxLen
	if end > len(clean) {
		end = len(clean)
	}
	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "…"
	}
	if end < len(clean) {
		suffix = "…"
	}
	return prefix + clean[start:end] + suffix
}

// --- Agent Profiles ---

func (s *Store) SaveProfile(p protocol.AgentProfile) (protocol.AgentProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.db.Exec(`
		INSERT INTO agent_profiles(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, p.ID, string(b), p.UpdatedAt.UnixNano())
	return p, err
}

func (s *Store) ListProfiles() ([]protocol.AgentProfile, error) {
	rows, err := s.db.Query(`SELECT data FROM agent_profiles ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.AgentProfile
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p protocol.AgentProfile
		if json.Unmarshal([]byte(raw), &p) == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM agent_profiles WHERE id = ?`, id)
	return err
}

// --- Plugin Settings ---

func (s *Store) GetPluginSettings(pluginID string) (map[string]any, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM plugin_settings WHERE plugin_id = ?`, pluginID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return map[string]any{}, nil
	}
	return m, nil
}

func (s *Store) SavePluginSettings(pluginID string, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if values == nil {
		values = map[string]any{}
	}
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO plugin_settings(plugin_id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(plugin_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, pluginID, string(b), time.Now().UTC().UnixNano())
	return err
}

// --- Workflows & Runs ---

func (s *Store) SaveWorkflow(wf protocol.WorkflowSpec) (protocol.WorkflowSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wf.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(wf)
	if err != nil {
		return wf, err
	}
	_, err = s.db.Exec(`
		INSERT INTO workflows(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, wf.ID, string(b), wf.UpdatedAt.UnixNano())
	return wf, err
}

func (s *Store) GetWorkflow(id string) (protocol.WorkflowSpec, bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM workflows WHERE id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.WorkflowSpec{}, false, nil
	}
	if err != nil {
		return protocol.WorkflowSpec{}, false, err
	}
	var wf protocol.WorkflowSpec
	return wf, true, json.Unmarshal([]byte(raw), &wf)
}

func (s *Store) ListWorkflows() ([]protocol.WorkflowSpec, error) {
	rows, err := s.db.Query(`SELECT data FROM workflows ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.WorkflowSpec
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var wf protocol.WorkflowSpec
		if json.Unmarshal([]byte(raw), &wf) == nil {
			out = append(out, wf)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteWorkflow(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	return err
}

func (s *Store) SaveWorkflowRun(run protocol.WorkflowRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
		INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data
	`, run.ID, run.WorkflowID, string(b), run.StartedAt.UnixNano())
	return err
}

func (s *Store) ListWorkflowRuns(workflowID string, limit int) ([]protocol.WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	var (
		rows *sql.Rows
		err  error
	)
	if workflowID != "" {
		rows, err = s.db.Query(`SELECT data FROM workflow_runs WHERE workflow_id = ? ORDER BY started_at DESC LIMIT ?`, workflowID, limit)
	} else {
		rows, err = s.db.Query(`SELECT data FROM workflow_runs ORDER BY started_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.WorkflowRun
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r protocol.WorkflowRun
		if json.Unmarshal([]byte(raw), &r) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// --- Connected Hosts (Hub) ---

func (s *Store) SaveConnectedHost(h protocol.ConnectedHost) (protocol.ConnectedHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if h.CreatedAt.IsZero() {
		h.CreatedAt = now
	}
	b, err := json.Marshal(h)
	if err != nil {
		return h, err
	}
	_, err = s.db.Exec(`
		INSERT INTO connected_hosts(id, data, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at
	`, h.ID, string(b), now.UnixNano())
	return h, err
}

func (s *Store) ListConnectedHosts() ([]protocol.ConnectedHost, error) {
	rows, err := s.db.Query(`SELECT data FROM connected_hosts ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.ConnectedHost
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var h protocol.ConnectedHost
		if json.Unmarshal([]byte(raw), &h) == nil {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeleteConnectedHost(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM connected_hosts WHERE id = ?`, id)
	return err
}

// --- Push Devices ---

func (s *Store) SavePushDevice(d protocol.PushDevice) (protocol.PushDevice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.RegisteredAt.IsZero() {
		d.RegisteredAt = time.Now().UTC()
	}
	b, err := json.Marshal(d)
	if err != nil {
		return d, err
	}
	_, err = s.db.Exec(`
		INSERT INTO push_devices(token, data, registered_at) VALUES (?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET data=excluded.data, registered_at=excluded.registered_at
	`, d.Token, string(b), d.RegisteredAt.UnixNano())
	return d, err
}

func (s *Store) ListPushDevices() ([]protocol.PushDevice, error) {
	rows, err := s.db.Query(`SELECT data FROM push_devices ORDER BY registered_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.PushDevice
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var d protocol.PushDevice
		if json.Unmarshal([]byte(raw), &d) == nil {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (s *Store) DeletePushDevice(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM push_devices WHERE token = ?`, token)
	return err
}
