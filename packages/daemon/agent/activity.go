//go:build !js

package agent

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	defaultActivityLimit  = 20
	activityTextLimit     = 2000
	activityToolInputSize = 400
	activityPageRows      = 200
)

// AgentActivity is a curated plain-text summary of an agent's recent timeline.
type AgentActivity struct {
	AgentID       string `json:"agentId"`
	UpdateCount   int    `json:"updateCount"`
	CurrentModeID string `json:"currentModeId,omitempty"`
	Content       string `json:"content"`
	// NextSinceSeq is set by ActivityRange when the range holds more entries than the limit allowed; pass it as sinceSeq to read on.
	NextSinceSeq int64 `json:"nextSinceSeq,omitempty"`
	// HasMore says older entries remain; read them with a larger offset.
	HasMore bool `json:"hasMore,omitempty"`
	// Matches lists the sequences of the entries an ActivitySearch query matched; Content shows them with the entries around them.
	Matches []int64 `json:"matches,omitempty"`
}

// Activity summarizes an agent's timeline entries, oldest first: the limit most recent ones after skipping the offset newest, so a reader pages back through a long conversation. HasMore says older entries remain.
func (m *Manager) Activity(agentID string, limit, offset int) (AgentActivity, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return AgentActivity{}, fmt.Errorf("agent %q not found", agentID)
	}
	if limit <= 0 {
		limit = defaultActivityLimit
	}
	offset = max(offset, 0)
	if m.timelineViews.has(agentID) || limit+offset > deepActivityCacheThreshold {
		view, err := m.getTimelineView(agentID, snap.Epoch, false)
		if err != nil {
			return AgentActivity{}, err
		}
		view.mu.RLock()
		n := len(view.actLines)
		end := max(n-offset, 0)
		start := max(end-limit, 0)
		content := strings.Join(view.actLines[start:end], "\n\n")
		count := end - start
		view.mu.RUnlock()
		return AgentActivity{
			AgentID:       agentID,
			UpdateCount:   count,
			CurrentModeID: snap.Mode,
			Content:       content,
			HasMore:       start > 0,
		}, nil
	}
	// Some rows (status, permission) produce no line, so read pages of rows back from the newest until enough entries are collected.
	var pages [][]string
	total := 0
	before := int64(math.MaxInt64)
	older := true
	for older && total < limit+offset {
		pageSize := min(1000, max(limit+offset-total, activityPageRows))
		rows, more, err := m.store.FetchTimelineBefore(agentID, before, pageSize, false)
		if err != nil {
			return AgentActivity{}, err
		}
		if len(rows) == 0 {
			older = false
			break
		}
		page := make([]string, 0, len(rows))
		for _, r := range rows {
			if line := activityLine(r.Item); line != "" {
				page = append(page, line)
			}
		}
		if len(page) > 0 {
			pages = append(pages, page)
			total += len(page)
		}
		before = rows[0].Sequence
		older = more
	}
	entries := make([]string, 0, total)
	for i := len(pages) - 1; i >= 0; i-- {
		entries = append(entries, pages[i]...)
	}
	end := max(len(entries)-offset, 0)
	start := max(end-limit, 0)
	entries = entries[start:end]
	return AgentActivity{
		AgentID:       agentID,
		UpdateCount:   len(entries),
		CurrentModeID: snap.Mode,
		Content:       strings.Join(entries, "\n\n"),
		HasMore:       start > 0 || older,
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
	case protocol.TimelineGoalTurn, protocol.TimelineGoalAchieved:
		return goalRowLine(item, activityTextLimit)
	case protocol.TimelineCompaction:
		if c := item.Compaction; c != nil {
			return "[Compaction] " + clip(c.Summary(item.Streaming), activityTextLimit)
		}
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s {
		if count == n {
			return s[:i] + "…"
		}
		count++
	}
	return s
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
