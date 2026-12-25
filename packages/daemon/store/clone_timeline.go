//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TimelineCheckpoint holds a turn's git checkpoint refs extracted from an active timeline row.
type TimelineCheckpoint struct {
	TurnID           string
	CheckpointRef    string
	EndCheckpointRef string
}

// HasActiveTimelineRow reports whether sessionID has an active (non-retired) timeline row at seq.
func (s *Store) HasActiveTimelineRow(sessionID string, seq int64) (bool, error) {
	if seq <= 0 {
		return false, nil
	}
	var exists bool
	err := s.roDB().QueryRow(
		`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND seq = ? AND retired = 0)`,
		sessionID, seq,
	).Scan(&exists)
	return exists, err
}

// ListTimelineCheckpoints returns the turn checkpoint refs present on active timeline rows of sessionID.
func (s *Store) ListTimelineCheckpoints(sessionID string) ([]TimelineCheckpoint, error) {
	rows, err := s.roDB().Query(`
		SELECT turn_id,
		       COALESCE(json_extract(item_json, '$.checkpointRef'), ''),
		       COALESCE(json_extract(item_json, '$.endCheckpointRef'), '')
		FROM timeline_rows
		WHERE session_id = ? AND retired = 0 AND turn_id != ''
		  AND (instr(item_json, '"checkpointRef"') > 0 OR instr(item_json, '"endCheckpointRef"') > 0)
		ORDER BY seq ASC
	`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimelineCheckpoint
	for rows.Next() {
		var cp TimelineCheckpoint
		if err := rows.Scan(&cp.TurnID, &cp.CheckpointRef, &cp.EndCheckpointRef); err != nil {
			return nil, err
		}
		if cp.CheckpointRef != "" || cp.EndCheckpointRef != "" {
			out = append(out, cp)
		}
	}
	return out, rows.Err()
}

// HasHandoffableTimelineRow reports whether sessionID has at least one active timeline row that contributes to a chat-history handoff.
func (s *Store) HasHandoffableTimelineRow(sessionID string) (bool, error) {
	var exists bool
	err := s.roDB().QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM timeline_rows
			WHERE session_id = ? AND retired = 0 AND (
				item_type IN ('tool_call', 'goal_turn', 'goal_achieved')
				OR (
					item_type IN ('user_message', 'assistant_message', 'error')
					AND trim(COALESCE(json_extract(item_json, '$.text'), ''), ' ' || char(9) || char(10) || char(13)) != ''
				)
				OR (
					item_type = 'user_message'
					AND COALESCE(json_array_length(item_json, '$.attachments'), 0) > 0
				)
			)
		)
	`, sessionID).Scan(&exists)
	return exists, err
}

// CloneTimeline copies srcSessionID's active (retired = 0) timeline rows up to maxSeq (all active rows when maxSeq <= 0)
// into dstSessionID inside a single SQLite transaction without unmarshaling or re-marshaling JSON in Go.
// It also clones the corresponding session_search_text (triggering FTS5 indexing) and tool-sourced session_files entries,
// preserving exact sequence remapping when srcSessionID has retired gaps or dstSessionID already has rows.
func (s *Store) CloneTimeline(srcSessionID, dstSessionID string, maxSeq int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var srcCount int
	var srcMaxSeq int64
	if maxSeq > 0 {
		err = tx.QueryRow(
			`SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq <= ?`,
			srcSessionID, maxSeq,
		).Scan(&srcCount, &srcMaxSeq)
	} else {
		err = tx.QueryRow(
			`SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`,
			srcSessionID,
		).Scan(&srcCount, &srcMaxSeq)
	}
	if err != nil {
		return 0, err
	}
	if srcCount == 0 {
		return 0, nil
	}

	var dstMaxSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getTimelineMaxSeq(dstSessionID); ok {
			dstMaxSeq = cached
		} else if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, dstSessionID).Scan(&dstMaxSeq); err != nil {
			return 0, err
		}
	} else if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`, dstSessionID).Scan(&dstMaxSeq); err != nil {
		return 0, err
	}

	var dstWorkspaceID string
	dstEpoch := 1
	hasDstSession := true
	err = tx.QueryRow(
		`SELECT workspace_id, COALESCE(CAST(json_extract(data, '$.epoch') AS INTEGER), 1) FROM sessions WHERE id = ?`,
		dstSessionID,
	).Scan(&dstWorkspaceID, &dstEpoch)
	if errors.Is(err, sql.ErrNoRows) {
		hasDstSession = false
		dstEpoch = 1
	} else if err != nil {
		return 0, err
	}
	if dstEpoch <= 0 {
		dstEpoch = 1
	}

	tsNano := time.Now().UTC().UnixNano()
	contiguous := dstMaxSeq == 0 && int64(srcCount) == srcMaxSeq

	var searchRes sql.Result
	if contiguous {
		if maxSeq > 0 {
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE session_id = ? AND retired = 0 AND seq <= ?
				ORDER BY seq ASC
			`, dstSessionID, dstEpoch, tsNano, srcSessionID, maxSeq); err != nil {
				return 0, err
			}
			searchRes, err = tx.Exec(`
				INSERT INTO session_search_text(session_id, seq, kind, text, ts)
				SELECT ?, seq, kind, text, ?
				FROM session_search_text
				WHERE session_id = ? AND kind != ? AND seq <= ?
			`, dstSessionID, tsNano, srcSessionID, protocol.SearchKindTitle, maxSeq)
			if err != nil {
				return 0, err
			}
			if hasDstSession {
				if _, err := tx.Exec(`
					INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, path, turn_seq, ?, source
					FROM session_files
					WHERE session_id = ? AND source = ? AND turn_seq <= ?
					ON CONFLICT(session_id, path, turn_seq) DO NOTHING
				`, dstSessionID, dstWorkspaceID, tsNano, srcSessionID, protocol.SessionFileSourceTool, maxSeq); err != nil {
					return 0, err
				}
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE session_id = ? AND retired = 0
				ORDER BY seq ASC
			`, dstSessionID, dstEpoch, tsNano, srcSessionID); err != nil {
				return 0, err
			}
			searchRes, err = tx.Exec(`
				INSERT INTO session_search_text(session_id, seq, kind, text, ts)
				SELECT ?, seq, kind, text, ?
				FROM session_search_text
				WHERE session_id = ? AND kind != ?
			`, dstSessionID, tsNano, srcSessionID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstSession {
				if _, err := tx.Exec(`
					INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, path, turn_seq, ?, source
					FROM session_files
					WHERE session_id = ? AND source = ?
					ON CONFLICT(session_id, path, turn_seq) DO NOTHING
				`, dstSessionID, dstWorkspaceID, tsNano, srcSessionID, protocol.SessionFileSourceTool); err != nil {
					return 0, err
				}
			}
		}
	} else {
		if maxSeq > 0 {
			searchRes, err = tx.Exec(`
				WITH mapped AS (
					SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
					FROM timeline_rows
					WHERE session_id = ? AND retired = 0 AND seq <= ?
				)
				INSERT INTO session_search_text(session_id, seq, kind, text, ts)
				SELECT ?, m.dst_seq, s.kind, s.text, ?
				FROM mapped m
				JOIN session_search_text s
				  ON s.session_id = ? AND s.seq = m.src_seq AND s.kind != ?
			`, dstMaxSeq, srcSessionID, maxSeq, dstSessionID, tsNano, srcSessionID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstSession {
				if _, err := tx.Exec(`
					WITH mapped AS (
						SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
						FROM timeline_rows
						WHERE session_id = ? AND retired = 0 AND seq <= ?
					)
					INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, f.path, m.dst_seq, ?, f.source
					FROM mapped m
					JOIN session_files f
					  ON f.session_id = ? AND f.turn_seq = m.src_seq AND f.source = ?
					ON CONFLICT(session_id, path, turn_seq) DO NOTHING
				`, dstMaxSeq, srcSessionID, maxSeq, dstSessionID, dstWorkspaceID, tsNano, srcSessionID, protocol.SessionFileSourceTool); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, ? + ROW_NUMBER() OVER (ORDER BY seq ASC), 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE session_id = ? AND retired = 0 AND seq <= ?
				ORDER BY seq ASC
			`, dstSessionID, dstEpoch, dstMaxSeq, tsNano, srcSessionID, maxSeq); err != nil {
				return 0, err
			}
		} else {
			searchRes, err = tx.Exec(`
				WITH mapped AS (
					SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
					FROM timeline_rows
					WHERE session_id = ? AND retired = 0
				)
				INSERT INTO session_search_text(session_id, seq, kind, text, ts)
				SELECT ?, m.dst_seq, s.kind, s.text, ?
				FROM mapped m
				JOIN session_search_text s
				  ON s.session_id = ? AND s.seq = m.src_seq AND s.kind != ?
			`, dstMaxSeq, srcSessionID, dstSessionID, tsNano, srcSessionID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstSession {
				if _, err := tx.Exec(`
					WITH mapped AS (
						SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
						FROM timeline_rows
						WHERE session_id = ? AND retired = 0
					)
					INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, f.path, m.dst_seq, ?, f.source
					FROM mapped m
					JOIN session_files f
					  ON f.session_id = ? AND f.turn_seq = m.src_seq AND f.source = ?
					ON CONFLICT(session_id, path, turn_seq) DO NOTHING
				`, dstMaxSeq, srcSessionID, dstSessionID, dstWorkspaceID, tsNano, srcSessionID, protocol.SessionFileSourceTool); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, ? + ROW_NUMBER() OVER (ORDER BY seq ASC), 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE session_id = ? AND retired = 0
				ORDER BY seq ASC
			`, dstSessionID, dstEpoch, dstMaxSeq, tsNano, srcSessionID); err != nil {
				return 0, err
			}
		}
	}

	var searchInserted int64
	if searchRes != nil {
		searchInserted, _ = searchRes.RowsAffected()
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}

	lastSeq := dstMaxSeq + int64(srcCount)
	if s.cache != nil {
		s.cache.setTimelineMaxSeq(dstSessionID, lastSeq)
		s.cache.setTimelineHeadSeq(dstSessionID, lastSeq)
		s.cache.invalidateTimeline(dstSessionID)
		if searchInserted > 0 {
			s.cache.invalidateSearch()
		}
	}
	return srcCount, nil
}
