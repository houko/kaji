package store

import (
	"database/sql"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnExtensionChunk is how many older rows one whole-turn extension query reads at a time.
const turnExtensionChunk = 100

// FetchTimelineTail returns the latest active rows, oldest first. With wholeTurns the page extends back to the start of the oldest turn it touches, so a large run can exceed limit. hasOlder reports whether active rows exist before the page.
func (s *Store) FetchTimelineTail(agentID string, limit int, wholeTurns bool) ([]protocol.TimelineRow, bool, error) {
	return s.FetchTimelineBefore(agentID, math.MaxInt64, limit, wholeTurns)
}

// FetchTimelineBefore returns up to limit active rows with seq < beforeSeq, oldest first, extended to whole turns when asked.
func (s *Store) FetchTimelineBefore(agentID string, beforeSeq int64, limit int, wholeTurns bool) ([]protocol.TimelineRow, bool, error) {
	if limit <= 0 || limit > 1000 {
		limit = protocol.DefaultTimelinePageSize
	}
	rows, err := s.activeRowsBefore(agentID, beforeSeq, limit)
	if err != nil || len(rows) == 0 {
		return rows, false, err
	}
	if wholeTurns {
		if rows, err = s.extendToTurnStart(agentID, rows); err != nil {
			return nil, false, err
		}
	}
	hasOlder, err := s.HasTimelineRowsBefore(agentID, rows[0].Sequence)
	return rows, hasOlder, err
}

// TimelineHeadSeq returns the newest active row sequence, or 0 for an empty timeline.
func (s *Store) TimelineHeadSeq(agentID string) (int64, error) {
	var head int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE agent_id = ? AND retired = 0`, agentID).Scan(&head)
	return head, err
}

// HasTimelineRowsAfter reports whether active rows exist with seq > afterSeq.
func (s *Store) HasTimelineRowsAfter(agentID string, afterSeq int64) (bool, error) {
	var exists int
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND seq > ?)`, agentID, afterSeq).Scan(&exists)
	return exists != 0, err
}

// ListTimelinePrompts returns the active user_message rows, oldest first.
func (s *Store) ListTimelinePrompts(agentID string) ([]protocol.TimelineRow, error) {
	q, err := s.db.Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND json_extract(item_json, '$.type') = ? ORDER BY seq ASC`, agentID, string(protocol.TimelineUserMessage))
	if err != nil {
		return nil, err
	}
	return scanTimelineRows(agentID, q)
}

// TurnRows returns the active rows of one turn, oldest first.
func (s *Store) TurnRows(agentID, turnID string) ([]protocol.TimelineRow, error) {
	q, err := s.db.Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND json_extract(item_json, '$.turnId') = ? ORDER BY seq ASC`, agentID, turnID)
	if err != nil {
		return nil, err
	}
	return scanTimelineRows(agentID, q)
}

func (s *Store) activeRowsBefore(agentID string, beforeSeq int64, limit int) ([]protocol.TimelineRow, error) {
	q, err := s.db.Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND seq < ? ORDER BY seq DESC LIMIT ?`, agentID, beforeSeq, limit)
	if err != nil {
		return nil, err
	}
	rows, err := scanTimelineRows(agentID, q)
	slices.Reverse(rows)
	return rows, err
}

// HasTimelineRowsBefore reports whether active rows exist with seq < seq.
func (s *Store) HasTimelineRowsBefore(agentID string, seq int64) (bool, error) {
	var exists int
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND seq < ?)`, agentID, seq).Scan(&exists)
	return exists != 0, err
}

// extendToTurnStart prepends the older rows of the turn the page's first row belongs to.
func (s *Store) extendToTurnStart(agentID string, rows []protocol.TimelineRow) ([]protocol.TimelineRow, error) {
	for !startsTurn(rows[0]) {
		older, err := s.activeRowsBefore(agentID, rows[0].Sequence, turnExtensionChunk)
		if err != nil {
			return nil, err
		}
		taken := 0
		done := len(older) < turnExtensionChunk
		for i := len(older) - 1; i >= 0; i-- {
			if !sameTurn(older[i], rows[0]) {
				done = true
				break
			}
			taken++
			if startsTurn(older[i]) {
				done = true
				break
			}
		}
		rows = append(slices.Clone(older[len(older)-taken:]), rows...)
		if done || taken == 0 {
			break
		}
	}
	return rows, nil
}

// startsTurn reports whether row opens a turn. Rows without a turn id fall back to Paseo's deterministic rule: a human prompt starts a turn.
func startsTurn(row protocol.TimelineRow) bool {
	return row.Item.TurnID == "" && row.Item.Type == protocol.TimelineUserMessage
}

// sameTurn reports whether an older row belongs to the turn of first, the page's current first row.
func sameTurn(older, first protocol.TimelineRow) bool {
	if first.Item.TurnID != "" {
		return older.Item.TurnID == first.Item.TurnID
	}
	return older.Item.TurnID == ""
}

func scanTimelineRows(agentID string, q *sql.Rows) ([]protocol.TimelineRow, error) {
	defer q.Close()
	var out []protocol.TimelineRow
	for q.Next() {
		var r protocol.TimelineRow
		var retired int
		var tsNano int64
		var itemJSON string
		if err := q.Scan(&r.Epoch, &r.Sequence, &retired, &tsNano, &itemJSON); err != nil {
			return nil, err
		}
		r.AgentID = agentID
		r.Retired = retired != 0
		r.Timestamp = time.Unix(0, tsNano).UTC()
		if err := json.Unmarshal([]byte(itemJSON), &r.Item); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, q.Err()
}
