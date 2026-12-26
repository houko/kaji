package session

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// promptPreviewRunes caps a prompt preview in session.timeline.list_prompts.
const promptPreviewRunes = 120

// fetchTimelinePage serves a tail, before or after page (Paseo docs/timeline-sync.md). A cursor from another epoch is stale: the page becomes a reset tail so the client replaces its history instead of merging rows from a rewound conversation.
func (m *Manager) fetchTimelinePage(req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	snap, ok := m.Get(req.SessionID)
	if !ok {
		return protocol.FetchTimelineResponse{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	limit := req.Limit
	if limit <= 0 {
		limit = protocol.DefaultTimelinePageSize
	}
	resp := protocol.FetchTimelineResponse{SessionID: req.SessionID, Epoch: snap.Epoch}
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
		resp.Rows, resp.HasOlder, err = m.store.FetchTimelineTail(req.SessionID, limit, req.WholeTurns)
	case protocol.TimelineDirectionBefore:
		resp.Rows, resp.HasOlder, err = m.store.FetchTimelineBefore(req.SessionID, cursor.Seq, limit, req.WholeTurns)
		if err == nil {
			resp.HasNewer, err = m.store.HasTimelineRowsAfter(req.SessionID, cursor.Seq-1)
		}
	case protocol.TimelineDirectionAfter:
		resp.Rows, resp.HasNewer, _, err = m.store.FetchTimeline(req.SessionID, cursor.Seq, limit, false)
		if err == nil && len(resp.Rows) > 0 {
			resp.HasOlder, err = m.store.HasTimelineRowsBefore(req.SessionID, resp.Rows[0].Sequence)
		}
		if err == nil {
			// Read after the rows, so a row retired in between is named although the page still has it.
			resp.RetiredSequences, err = m.store.RetiredTimelineSeqs(req.SessionID, snap.Epoch)
		}
	}
	if err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	if resp.LastSequence, err = m.store.TimelineHeadSeq(req.SessionID); err != nil {
		return protocol.FetchTimelineResponse{}, err
	}
	boundTimelineRows(resp.Rows)
	if n := rowsInPage(resp.Rows, dir != protocol.TimelineDirectionAfter); n < len(resp.Rows) {
		// What does not fit is left out at the far end, where the next page goes on, also when that is in the middle of a turn.
		if dir == protocol.TimelineDirectionAfter {
			resp.Rows, resp.HasNewer = resp.Rows[:n], true
		} else {
			resp.Rows, resp.HasOlder = resp.Rows[len(resp.Rows)-n:], true
		}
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
	return resp, nil
}

// TimelineFreshness answers a subscription cursor check: current when the epoch matches, the cursor is at the head of the active rows and no row of the epoch was taken back, which the client may have missed and only a page tells it. The snapshot is returned for current sessions, whose clients skip the fetch that would otherwise refresh it.
func (m *Manager) TimelineFreshness(sessionID string, cursor protocol.TimelineCursor) (protocol.TimelineFreshness, *protocol.SessionSnapshot) {
	snap, ok := m.Get(sessionID)
	if !ok || cursor.Epoch != snap.Epoch {
		return protocol.TimelineBehind, nil
	}
	head, err := m.store.TimelineHeadSeq(sessionID)
	if err != nil || cursor.Seq < head {
		return protocol.TimelineBehind, nil
	}
	if retired, err := m.store.RetiredTimelineSeqs(sessionID, snap.Epoch); err != nil || len(retired) > 0 {
		return protocol.TimelineBehind, nil
	}
	return protocol.TimelineCurrent, &snap
}

// ListTimelinePrompts lists a session's active human prompts with a one-line preview, oldest first.
func (m *Manager) ListTimelinePrompts(sessionID string) (protocol.ListTimelinePromptsResponse, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return protocol.ListTimelinePromptsResponse{}, fmt.Errorf("session %q not found", sessionID)
	}
	rows, err := m.store.ListTimelinePrompts(sessionID)
	if err != nil {
		return protocol.ListTimelinePromptsResponse{}, err
	}
	resp := protocol.ListTimelinePromptsResponse{SessionID: sessionID, Epoch: snap.Epoch, Prompts: make([]protocol.TimelinePrompt, 0, len(rows))}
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
	return clip(line, promptPreviewRunes)
}

// boundTimelineRows bounds rows read from storage, which may predate item bounding.
func boundTimelineRows(rows []protocol.TimelineRow) {
	for i := range rows {
		rows[i].Item = protocol.BoundTimelineItem(rows[i].Item)
	}
}

// rowsInPage returns how many of rows fit into one page, counted from the newest or from the oldest. It is at least one, so that reading page by page always gets on.
func rowsInPage(rows []protocol.TimelineRow, newest bool) int {
	size := 0
	for n := range rows {
		i := n
		if newest {
			i = len(rows) - 1 - n
		}
		b, err := json.Marshal(&rows[i])
		if size += len(b) + 1; n > 0 && (err != nil || size > protocol.TimelinePageBudget) {
			return n
		}
	}
	return len(rows)
}

// changeRequestCreateCommand matches the forge CLI commands that open a change request and print its URL.
var changeRequestCreateCommand = regexp.MustCompile(`\b(?:gh\s+pr\s+create|glab\s+mr\s+create|tea\s+(?:pr|pulls)\s+create)\b`)

// lastTurnScanRows bounds how far back the latest turn is read when scanning it for change request URLs.
const lastTurnScanRows = 400

// ChangeRequestMention is a pull/merge request URL found in a session's output; Created marks one printed by the session's own create command.
type ChangeRequestMention struct {
	Ref     protocol.ChangeRequestRef
	Created bool
}

// ChangeRequestMentions scans assistant prose and tool output in rows for change request URLs, as Cindy's session PR association does, in order of first appearance. A URL printed by a create command counts as created even when the prose mentions it first.
func ChangeRequestMentions(rows []protocol.TimelineRow) []ChangeRequestMention {
	var out []ChangeRequestMention
	index := map[string]int{}
	add := func(text string, created bool) {
		for _, ref := range protocol.ExtractChangeRequestRefs(text) {
			if i, ok := index[ref.URL]; ok {
				out[i].Created = out[i].Created || created
				continue
			}
			index[ref.URL] = len(out)
			out = append(out, ChangeRequestMention{Ref: ref, Created: created})
		}
	}
	for _, r := range rows {
		switch r.Item.Type {
		case protocol.TimelineAssistantMessage:
			add(r.Item.Text, false)
		case protocol.TimelineToolCall:
			if d := r.Item.Detail; d != nil && r.Item.ToolStatus != protocol.ToolCallRunning {
				add(d.Output, changeRequestCreateCommand.MatchString(d.Command))
				add(d.Content, false)
			}
		}
	}
	return out
}

// LastTurnChangeRequestMentions scans the session's latest turn for change request URLs.
func (m *Manager) LastTurnChangeRequestMentions(sessionID string) ([]ChangeRequestMention, error) {
	rows, _, err := m.store.FetchTimelineTail(sessionID, lastTurnScanRows, true)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if turn := rows[len(rows)-1].Item.TurnID; turn != "" {
		kept := rows[:0]
		for _, r := range rows {
			if r.Item.TurnID == turn {
				kept = append(kept, r)
			}
		}
		rows = kept
	}
	return ChangeRequestMentions(rows), nil
}
