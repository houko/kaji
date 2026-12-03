//go:build !js

package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

const (
	defaultActivityLimit  = 20
	activityTextLimit     = 2000
	activityToolInputSize = 400
)

// AgentActivity is a curated plain-text summary of an agent's recent timeline.
type AgentActivity struct {
	AgentID       string `json:"agentId"`
	UpdateCount   int    `json:"updateCount"`
	CurrentModeID string `json:"currentModeId,omitempty"`
	Content       string `json:"content"`
	// NextSinceSeq is set by ActivityRange when the range holds more entries than the limit allowed; pass it as sinceSeq to read on.
	NextSinceSeq int64 `json:"nextSinceSeq,omitempty"`
}

// Activity summarizes the most recent timeline entries of an agent, oldest first.
func (m *Manager) Activity(agentID string, limit int) (AgentActivity, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return AgentActivity{}, fmt.Errorf("agent %q not found", agentID)
	}
	if limit <= 0 {
		limit = defaultActivityLimit
	}
	// Some rows (status, permission) produce no line, so read more rows than entries are wanted.
	rows, _, err := m.store.FetchTimelineTail(agentID, min(max(limit*4, 200), 1000), false)
	if err != nil {
		return AgentActivity{}, err
	}
	var entries []string
	for _, r := range rows {
		if line := activityLine(r.Item); line != "" {
			entries = append(entries, line)
		}
	}
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return AgentActivity{
		AgentID:       agentID,
		UpdateCount:   len(entries),
		CurrentModeID: snap.Mode,
		Content:       strings.Join(entries, "\n\n"),
	}, nil
}

// ActivityRange summarizes an agent's timeline entries with sequence numbers from sinceSeq through untilSeq (0 for no upper bound), oldest first, each prefixed with its sequence so omitted history named by a context handoff can be paged in.
func (m *Manager) ActivityRange(agentID string, sinceSeq, untilSeq int64, limit int) (AgentActivity, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return AgentActivity{}, fmt.Errorf("agent %q not found", agentID)
	}
	if limit <= 0 {
		limit = defaultActivityLimit
	}
	act := AgentActivity{AgentID: agentID, CurrentModeID: snap.Mode}
	var entries []string
	after := max(sinceSeq, 1) - 1
	for {
		rows, hasMore, _, err := m.store.FetchTimeline(agentID, after, 1000, false)
		if err != nil {
			return AgentActivity{}, err
		}
		for _, r := range rows {
			if untilSeq > 0 && r.Sequence > untilSeq {
				hasMore = false
				break
			}
			line := activityLine(r.Item)
			if line == "" {
				continue
			}
			if len(entries) == limit {
				act.NextSinceSeq = r.Sequence
				hasMore = false
				break
			}
			entries = append(entries, fmt.Sprintf("#%d %s", r.Sequence, line))
		}
		if !hasMore || len(rows) == 0 {
			break
		}
		after = rows[len(rows)-1].Sequence
	}
	act.UpdateCount = len(entries)
	act.Content = strings.Join(entries, "\n\n")
	return act, nil
}

func activityLine(item protocol.TimelineItem) string {
	switch item.Type {
	case protocol.TimelineUserMessage:
		return "[User] " + clip(strings.TrimSpace(item.Text), activityTextLimit)
	case protocol.TimelineAssistantMessage:
		return clip(strings.TrimSpace(item.Text), activityTextLimit)
	case protocol.TimelineReasoning:
		if t := strings.TrimSpace(item.Text); t != "" {
			return "[Thought] " + clip(t, activityTextLimit)
		}
	case protocol.TimelineToolCall:
		line := "[Tool] " + item.ToolName
		if d := item.Detail; d != nil {
			switch {
			case d.Type == protocol.ToolDetailSubAgent && d.Output != "":
				return "[" + item.ToolName + " " + d.Description + "] " + clip(strings.TrimSpace(d.Output), activityTextLimit)
			case d.Command != "":
				line += " $ " + clip(d.Command, activityToolInputSize)
			case d.FilePath != "":
				line += " " + d.FilePath
			case d.Query != "":
				line += " " + clip(d.Query, activityToolInputSize)
			case d.URL != "":
				line += " " + d.URL
			case len(d.RawInput) > 0:
				if b, err := json.Marshal(d.RawInput); err == nil {
					line += " " + clip(string(b), activityToolInputSize)
				}
			}
		}
		if item.ToolStatus != "" {
			line += " (" + string(item.ToolStatus) + ")"
		}
		return line
	case protocol.TimelineTodo:
		var parts []string
		for _, t := range item.Todos {
			parts = append(parts, "- ["+t.Status+"] "+t.Content)
		}
		if len(parts) > 0 {
			return "[Todo]\n" + strings.Join(parts, "\n")
		}
	case protocol.TimelineError:
		return "[Error] " + clip(item.Text, activityTextLimit)
	}
	return ""
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// LastAssistantText returns the agent's most recent assistant message.
func (m *Manager) LastAssistantText(agentID string) string {
	return m.lastAssistantText(agentID)
}

// PendingPermission pairs a pending permission request with its agent's status.
type PendingPermission struct {
	AgentID string                          `json:"agentId"`
	Status  protocol.AgentStatus            `json:"status"`
	Request protocol.AgentPermissionRequest `json:"request"`
}

// PendingPermissions lists pending permission requests across all agents.
func (m *Manager) PendingPermissions() []PendingPermission {
	var out []PendingPermission
	for _, a := range m.List("", true) {
		for _, p := range a.PendingPermissions {
			out = append(out, PendingPermission{AgentID: a.ID, Status: a.Status, Request: p})
		}
	}
	return out
}
