package store

import (
	"database/sql"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// FetchTimelineTail returns the latest active rows, oldest first. With wholeTurns the page extends back to the start of the oldest turn it touches, so a large run can exceed limit. hasOlder reports whether active rows exist before the page.
func (s *Store) FetchTimelineTail(sessionID string, limit int, wholeTurns bool) ([]protocol.TimelineRow, bool, error) {
	return s.FetchTimelineBefore(sessionID, math.MaxInt64, limit, wholeTurns)
}

// FetchTimelineBefore returns up to limit active rows with seq < beforeSeq, oldest first, extended to whole turns when asked.
func (s *Store) FetchTimelineBefore(sessionID string, beforeSeq int64, limit int, wholeTurns bool) ([]protocol.TimelineRow, bool, error) {
	if limit <= 0 || limit > 1000 {
		limit = protocol.DefaultTimelinePageSize
	}
	var (
		cacheKey timelinePageKey
		cacheGen uint64
	)
	if s.cache != nil {
		cacheKey = timelinePageKey{
			agentID:  sessionID,
			cursor:   beforeSeq,
			limit:    limit,
			flag:     wholeTurns,
			isBefore: true,
		}
		if cached, hasOlder, hit, gen := s.cache.getTimelinePage(cacheKey); hit {
			return cached, hasOlder, nil
		} else {
			cacheGen = gen
		}
	}
	rows, err := s.activeRowsBefore(sessionID, beforeSeq, limit)
	if err != nil || len(rows) == 0 {
		if err == nil && s.cache != nil {
			s.cache.setTimelinePage(cacheKey, cacheGen, rows, false)
		}
		return rows, false, err
	}
	if wholeTurns {
		if rows, err = s.extendToTurnStart(sessionID, rows); err != nil {
			return nil, false, err
		}
	}
	hasOlder, err := s.HasTimelineRowsBefore(sessionID, rows[0].Sequence)
	if err == nil && s.cache != nil {
		s.cache.setTimelinePage(cacheKey, cacheGen, rows, hasOlder)
	}
	return rows, hasOlder, err
}

// TimelineHeadSeq returns the newest active row sequence, or 0 for an empty timeline.
func (s *Store) TimelineHeadSeq(sessionID string) (int64, error) {
	if s.cache != nil {
		if head, ok := s.cache.getTimelineHeadSeq(sessionID); ok {
			return head, nil
		}
	}
	var head int64
	var err error
	if s.stmts != nil && s.stmts.timelineHeadSeq != nil {
		err = s.stmts.timelineHeadSeq.QueryRow(sessionID).Scan(&head)
	} else {
		err = s.roDB().QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`, sessionID).Scan(&head)
	}
	if err == nil && s.cache != nil {
		s.cache.setTimelineHeadSeq(sessionID, head)
	}
	return head, err
}

// HasTimelineRowsAfter reports whether active rows exist with seq > afterSeq.
func (s *Store) HasTimelineRowsAfter(sessionID string, afterSeq int64) (bool, error) {
	if s.cache != nil {
		head, err := s.TimelineHeadSeq(sessionID)
		if err != nil {
			return false, err
		}
		return head > afterSeq, nil
	}
	var exists int
	var err error
	if s.stmts != nil && s.stmts.hasTimelineRowsAfter != nil {
		err = s.stmts.hasTimelineRowsAfter.QueryRow(sessionID, afterSeq).Scan(&exists)
	} else {
		err = s.roDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ?)`, sessionID, afterSeq).Scan(&exists)
	}
	return exists != 0, err
}

// RetiredTimelineSeqs returns the sequences of the rows retired within epoch, oldest first. A rewind starts a new epoch, so the rows it removed are not among those of the current one.
func (s *Store) RetiredTimelineSeqs(sessionID string, epoch int) ([]int64, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getTimelineRetiredSeqs(sessionID, epoch); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.retiredTimelineSeqs != nil {
		q, err = s.stmts.retiredTimelineSeqs.Query(sessionID, epoch)
	} else {
		q, err = s.roDB().Query(`SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 1 AND epoch = ? ORDER BY seq ASC`, sessionID, epoch)
	}
	if err != nil {
		return nil, err
	}
	defer q.Close()
	var out []int64
	var seq int64
	scanArgs := []any{&seq}
	for q.Next() {
		if err := q.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out = append(out, seq)
	}
	if err := q.Err(); err != nil {
		return nil, err
	}
	if s.cache != nil {
		s.cache.setTimelineRetiredSeqs(sessionID, epoch, cacheGen, out)
	}
	return out, nil
}

// ListTimelinePrompts returns the active user_message rows, oldest first.
func (s *Store) ListTimelinePrompts(sessionID string) ([]protocol.TimelineRow, error) {
	var cacheGen uint64
	if s.cache != nil {
		if cached, hit, gen := s.cache.getTimelinePrompts(sessionID); hit {
			return cached, nil
		} else {
			cacheGen = gen
		}
	}
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.listTimelinePrompts != nil {
		q, err = s.stmts.listTimelinePrompts.Query(sessionID)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_type = 'user_message' ORDER BY seq ASC`, sessionID)
	}
	if err != nil {
		return nil, err
	}
	rows, err := scanTimelineRows(sessionID, q, 64)
	if err == nil && s.cache != nil {
		s.cache.setTimelinePrompts(sessionID, cacheGen, rows)
	}
	return rows, err
}

// TurnRows returns the active rows of one turn, oldest first.
func (s *Store) TurnRows(sessionID, turnID string) ([]protocol.TimelineRow, error) {
	if turnID == "" {
		return nil, nil
	}
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.turnRows != nil {
		q, err = s.stmts.turnRows.Query(sessionID, turnID)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND +retired = 0 ORDER BY seq ASC`, sessionID, turnID)
	}
	if err != nil {
		return nil, err
	}
	return scanTimelineRows(sessionID, q, 16)
}

func (s *Store) activeRowsBefore(sessionID string, beforeSeq int64, limit int) ([]protocol.TimelineRow, error) {
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.activeRowsBefore != nil {
		q, err = s.stmts.activeRowsBefore.Query(sessionID, beforeSeq, limit)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? ORDER BY seq DESC LIMIT ?`, sessionID, beforeSeq, limit)
	}
	if err != nil {
		return nil, err
	}
	rows, err := scanTimelineRows(sessionID, q, min(limit, 256))
	slices.Reverse(rows)
	return rows, err
}

func (s *Store) activeRowsRange(sessionID string, afterSeq, beforeSeq int64) ([]protocol.TimelineRow, error) {
	var (
		q   *sql.Rows
		err error
	)
	if s.stmts != nil && s.stmts.activeRowsRange != nil {
		q, err = s.stmts.activeRowsRange.Query(sessionID, afterSeq, beforeSeq)
	} else {
		q, err = s.roDB().Query(`SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? AND seq < ? ORDER BY seq ASC`, sessionID, afterSeq, beforeSeq)
	}
	if err != nil {
		return nil, err
	}
	return scanTimelineRows(sessionID, q, 32)
}

// HasTimelineRowsBefore reports whether active rows exist with seq < seq.
func (s *Store) HasTimelineRowsBefore(sessionID string, seq int64) (bool, error) {
	if seq <= 1 {
		return false, nil
	}
	var exists int
	var err error
	if s.stmts != nil && s.stmts.hasTimelineRowsBefore != nil {
		err = s.stmts.hasTimelineRowsBefore.QueryRow(sessionID, seq).Scan(&exists)
	} else {
		err = s.roDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ?)`, sessionID, seq).Scan(&exists)
	}
	return exists != 0, err
}

// extendToTurnStart prepends the older rows of the turn the page's first row belongs to.
func (s *Store) extendToTurnStart(sessionID string, rows []protocol.TimelineRow) ([]protocol.TimelineRow, error) {
	first := rows[0]
	if startsTurn(first) || first.Sequence <= 1 {
		return rows, nil
	}
	var afterSeq int64
	if first.Item.TurnID != "" {
		var prevSeq int64
		var err error
		if s.stmts != nil && s.stmts.prevDiffTurnSeq != nil {
			err = s.stmts.prevDiffTurnSeq.QueryRow(sessionID, first.Sequence, first.Item.TurnID).Scan(&prevSeq)
		} else {
			err = s.roDB().QueryRow(`SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND turn_id != ? ORDER BY seq DESC LIMIT 1`, sessionID, first.Sequence, first.Item.TurnID).Scan(&prevSeq)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			afterSeq = prevSeq
		}
	} else {
		var stopSeq int64
		var stopTurnID, stopType string
		var err error
		if s.stmts != nil && s.stmts.prevLegacyTurnStop != nil {
			err = s.stmts.prevLegacyTurnStop.QueryRow(sessionID, first.Sequence).Scan(&stopSeq, &stopTurnID, &stopType)
		} else {
			err = s.roDB().QueryRow(`SELECT seq, turn_id, item_type FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND (turn_id != '' OR item_type = 'user_message') ORDER BY seq DESC LIMIT 1`, sessionID, first.Sequence).Scan(&stopSeq, &stopTurnID, &stopType)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			if stopTurnID != "" {
				afterSeq = stopSeq
			} else {
				// stopType == "user_message": include this opening prompt row.
				afterSeq = stopSeq - 1
			}
		}
	}
	if afterSeq+1 >= first.Sequence {
		return rows, nil
	}
	older, err := s.activeRowsRange(sessionID, afterSeq, first.Sequence)
	if err != nil || len(older) == 0 {
		return rows, err
	}
	combined := make([]protocol.TimelineRow, len(older)+len(rows))
	copy(combined, older)
	copy(combined[len(older):], rows)
	return combined, nil
}

// startsTurn reports whether row opens a turn. Rows without a turn id fall back to Paseo's deterministic rule: a human prompt starts a turn.
func startsTurn(row protocol.TimelineRow) bool {
	return row.Item.TurnID == "" && row.Item.Type == protocol.TimelineUserMessage
}

func scanTimelineRows(sessionID string, q *sql.Rows, capHint int) ([]protocol.TimelineRow, error) {
	defer q.Close()
	var out []protocol.TimelineRow
	if capHint > 0 {
		out = make([]protocol.TimelineRow, 0, capHint)
	}
	var (
		epoch    int
		seq      int64
		retired  int
		tsNano   int64
		itemJSON string
		slab     detailSlab
	)
	scanArgs := []any{&epoch, &seq, &retired, &tsNano, &itemJSON}
	for q.Next() {
		if err := q.Scan(scanArgs...); err != nil {
			return nil, err
		}
		out = append(out, protocol.TimelineRow{
			SessionID: sessionID,
			Epoch:     epoch,
			Sequence:  seq,
			Retired:   retired != 0,
			Timestamp: time.Unix(0, tsNano).UTC(),
		})
		if err := unmarshalTimelineItemFast(itemJSON, &out[len(out)-1].Item, &slab); err != nil {
			return nil, err
		}
	}
	return out, q.Err()
}
