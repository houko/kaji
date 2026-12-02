package agent

import (
	"fmt"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// promptPreviewRunes caps a prompt preview in agent.timeline.list_prompts.
const promptPreviewRunes = 120

// fetchTimelinePage serves a tail, before or after page (Paseo docs/timeline-sync.md). A cursor from another epoch is stale: the page becomes a reset tail so the client replaces its history instead of merging rows from a rewound conversation.
func (m *Manager) fetchTimelinePage(req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	snap, ok := m.Get(req.AgentID)
	if !ok {
		return protocol.FetchTimelineResponse{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = protocol.DefaultTimelinePageSize
	}
	resp := protocol.FetchTimelineResponse{AgentID: req.AgentID, Epoch: snap.Epoch}
	dir := req.Direction
	cursor := protocol.TimelineCursor{Epoch: snap.Epoch}
	switch dir {
	case protocol.TimelineDirectionTail:
	case protocol.TimelineDirectionBefore, protocol.TimelineDirectionAfter:
		if req.Cursor != nil {
			cursor = *req.Cursor
		} else if dir == protocol.TimelineDirectionBefore {
			dir = protocol.TimelineDirectionTail
		}
		if cursor.Epoch != snap.Epoch {
			resp.Reset = true
			resp.StaleCursor = true
			dir = protocol.TimelineDirectionTail
		}
	default:
		return protocol.FetchTimelineResponse{}, fmt.Errorf("unsupported timeline direction %q", req.Direction)
	}
	resp.Direction = dir

	var err error
	switch dir {
	case protocol.TimelineDirectionTail:
		resp.Rows, resp.HasOlder, err = m.store.FetchTimelineTail(req.AgentID, limit, req.WholeTurns)
	case protocol.TimelineDirectionBefore:
		resp.Rows, resp.HasOlder, err = m.store.FetchTimelineBefore(req.AgentID, cursor.Seq, limit, req.WholeTurns)
		if err == nil {
			resp.HasNewer, err = m.store.HasTimelineRowsAfter(req.AgentID, cursor.Seq-1)
		}
	case protocol.TimelineDirectionAfter:
		resp.Rows, resp.HasNewer, _, err = m.store.FetchTimeline(req.AgentID, cursor.Seq, limit, false)
		if err == nil && len(resp.Rows) > 0 {
			resp.HasOlder, err = m.store.HasTimelineRowsBefore(req.AgentID, resp.Rows[0].Sequence)
		}
	}
	if err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	if resp.LastSequence, err = m.store.TimelineHeadSeq(req.AgentID); err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	resp.HasMore = resp.HasNewer
	if n := len(resp.Rows); n > 0 {
		resp.StartCursor = &protocol.TimelineCursor{Epoch: snap.Epoch, Seq: resp.Rows[0].Sequence}
		resp.EndCursor = &protocol.TimelineCursor{Epoch: snap.Epoch, Seq: resp.Rows[n-1].Sequence}
	} else if dir == protocol.TimelineDirectionAfter {
		// An empty catch-up keeps the client's end where it was.
		resp.EndCursor = &protocol.TimelineCursor{Epoch: snap.Epoch, Seq: cursor.Seq}
	}
	if resp.Rows == nil {
		resp.Rows = []protocol.TimelineRow{}
	}
	boundTimelineRows(resp.Rows)
	return resp, nil
}

// TimelineFreshness answers a subscription cursor check: current when the epoch matches and the cursor is at the head of the active rows. The snapshot is returned for current agents, whose clients skip the fetch that would otherwise refresh it.
func (m *Manager) TimelineFreshness(agentID string, cursor protocol.TimelineCursor) (protocol.TimelineFreshness, *protocol.AgentSnapshot) {
	snap, ok := m.Get(agentID)
	if !ok || cursor.Epoch != snap.Epoch {
		return protocol.TimelineBehind, nil
	}
	head, err := m.store.TimelineHeadSeq(agentID)
	if err != nil || cursor.Seq < head {
		return protocol.TimelineBehind, nil
	}
	return protocol.TimelineCurrent, &snap
}

// ListTimelinePrompts lists an agent's active human prompts with a one-line preview, oldest first.
func (m *Manager) ListTimelinePrompts(agentID string) (protocol.ListTimelinePromptsResponse, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return protocol.ListTimelinePromptsResponse{}, fmt.Errorf("agent %q not found", agentID)
	}
	rows, err := m.store.ListTimelinePrompts(agentID)
	if err != nil {
		return protocol.ListTimelinePromptsResponse{}, err
	}
	resp := protocol.ListTimelinePromptsResponse{AgentID: agentID, Epoch: snap.Epoch, Prompts: make([]protocol.TimelinePrompt, 0, len(rows))}
	for _, r := range rows {
		resp.Prompts = append(resp.Prompts, protocol.TimelinePrompt{Seq: r.Sequence, Timestamp: r.Timestamp, Preview: promptPreview(r.Item.Text)})
	}
	return resp, nil
}

func promptPreview(text string) string {
	line := strings.TrimSpace(text)
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	if r := []rune(line); len(r) > promptPreviewRunes {
		return string(r[:promptPreviewRunes]) + "…"
	}
	return line
}

// boundTimelineRows bounds rows read from storage, which may predate item bounding.
func boundTimelineRows(rows []protocol.TimelineRow) {
	for i := range rows {
		rows[i].Item = protocol.BoundTimelineItem(rows[i].Item)
	}
}
