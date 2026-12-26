//go:build !js

package session

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	defaultActivityLimit  = 20
	activityTextLimit     = 2000
	activityToolInputSize = 400
	activityPageRows      = 200
)

// SessionActivity is a curated plain-text summary of a session's recent timeline.
type SessionActivity struct {
	SessionID     string `json:"sessionId"`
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

// Activity summarizes a session's timeline entries, oldest first: the limit most recent ones after skipping the offset newest, so a reader pages back through a long conversation. HasMore says older entries remain.
func (m *Manager) Activity(sessionID string, limit, offset int) (SessionActivity, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return SessionActivity{}, fmt.Errorf("session %q not found", sessionID)
	}
	if limit <= 0 {
		limit = defaultActivityLimit
	}
	offset = max(offset, 0)
	if m.timelineViews.has(sessionID) || limit+offset > deepActivityCacheThreshold {
		view, err := m.getTimelineView(sessionID, snap.Epoch, false)
		if err != nil {
			return SessionActivity{}, err
		}
		view.mu.RLock()
		n := len(view.actLines)
		end := max(n-offset, 0)
		start := max(end-limit, 0)
		content := strings.Join(view.actLines[start:end], "\n\n")
		count := end - start
		view.mu.RUnlock()
		return SessionActivity{
			SessionID:     sessionID,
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
		rows, more, err := m.store.FetchTimelineBefore(sessionID, before, pageSize, false)
		if err != nil {
			return SessionActivity{}, err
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
	return SessionActivity{
		SessionID:     sessionID,
		UpdateCount:   len(entries),
		CurrentModeID: snap.Mode,
		Content:       strings.Join(entries, "\n\n"),
		HasMore:       start > 0 || older,
	}, nil
}

// ActivityRange summarizes a session's timeline entries with sequence numbers from sinceSeq through untilSeq (0 for no upper bound), oldest first, each prefixed with its sequence so omitted history named by a context handoff can be paged in.
func (m *Manager) ActivityRange(sessionID string, sinceSeq, untilSeq int64, limit int) (SessionActivity, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return SessionActivity{}, fmt.Errorf("session %q not found", sessionID)
	}
	if limit <= 0 {
		limit = defaultActivityLimit
	}
	act := SessionActivity{SessionID: sessionID, CurrentModeID: snap.Mode}
	var entries []string
	after := max(sinceSeq, 1) - 1
	for {
		rows, hasMore, _, err := m.store.FetchTimeline(sessionID, after, 1000, false)
		if err != nil {
			return SessionActivity{}, err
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
			entries = append(entries, "#"+strconv.FormatInt(r.Sequence, 10)+" "+line)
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
		if d := item.Detail; d != nil && d.Type == protocol.ToolDetailSubAgent && d.Output != "" {
			out := clip(strings.TrimSpace(d.Output), activityTextLimit)
			var b strings.Builder
			b.Grow(len(item.ToolName) + len(d.Description) + len(out) + 4)
			b.WriteByte('[')
			b.WriteString(item.ToolName)
			b.WriteByte(' ')
			b.WriteString(d.Description)
			b.WriteString("] ")
			b.WriteString(out)
			return b.String()
		}
		var suffix, sep string
		if d := item.Detail; d != nil {
			switch {
			case d.Command != "":
				sep = " $ "
				suffix = clip(d.Command, activityToolInputSize)
			case d.FilePath != "":
				sep = " "
				suffix = d.FilePath
			case d.Query != "":
				sep = " "
				suffix = clip(d.Query, activityToolInputSize)
			case d.URL != "":
				sep = " "
				suffix = d.URL
			case len(d.RawInput) > 0:
				if raw, err := json.Marshal(d.RawInput); err == nil {
					sep = " "
					suffix = clip(string(raw), activityToolInputSize)
				}
			}
		}
		var b strings.Builder
		est := len("[Tool] ") + len(item.ToolName) + len(sep) + len(suffix)
		if item.ToolStatus != "" {
			est += len(item.ToolStatus) + 3
		}
		b.Grow(est)
		b.WriteString("[Tool] ")
		b.WriteString(item.ToolName)
		if sep != "" {
			b.WriteString(sep)
			b.WriteString(suffix)
		}
		if item.ToolStatus != "" {
			b.WriteString(" (")
			b.WriteString(string(item.ToolStatus))
			b.WriteByte(')')
		}
		return b.String()
	case protocol.TimelineTodo:
		if len(item.Todos) > 0 {
			est := len("[Todo]")
			for i := range item.Todos {
				est += len("\n- [] ") + len(item.Todos[i].Status) + len(item.Todos[i].Content)
			}
			var b strings.Builder
			b.Grow(est)
			b.WriteString("[Todo]")
			for i := range item.Todos {
				b.WriteString("\n- [")
				b.WriteString(item.Todos[i].Status)
				b.WriteString("] ")
				b.WriteString(item.Todos[i].Content)
			}
			return b.String()
		}
	case protocol.TimelineError:
		return "[Error] " + clip(item.Text, activityTextLimit)
	case protocol.TimelineTurnInterrupted:
		return "[Interrupted] " + item.Text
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

// LastAssistantText returns the session's most recent assistant message.
func (m *Manager) LastAssistantText(sessionID string) string {
	return m.lastAssistantText(sessionID)
}

// PendingPermission pairs a pending permission request with its session's status.
type PendingPermission struct {
	SessionID string                            `json:"sessionId"`
	Status    protocol.SessionStatus            `json:"status"`
	Request   protocol.SessionPermissionRequest `json:"request"`
}

// PendingPermissions lists pending permission requests across all sessions.
func (m *Manager) PendingPermissions() []PendingPermission {
	var out []PendingPermission
	for _, a := range m.List("", true) {
		for _, p := range a.PendingPermissions {
			out = append(out, PendingPermission{SessionID: a.ID, Status: a.Status, Request: p})
		}
	}
	return out
}
