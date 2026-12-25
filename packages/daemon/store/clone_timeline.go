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

// HasActiveTimelineRow reports whether agentID has an active (non-retired) timeline row at seq.
func (s *Store) HasActiveTimelineRow(agentID string, seq int64) (bool, error) {
	if seq <= 0 {
		return false, nil
	}
	var exists bool
	err := s.roDB().QueryRow(
		`SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE agent_id = ? AND seq = ? AND retired = 0)`,
		agentID, seq,
	).Scan(&exists)
	return exists, err
}

// ListTimelineCheckpoints returns the turn checkpoint refs present on active timeline rows of agentID.
func (s *Store) ListTimelineCheckpoints(agentID string) ([]TimelineCheckpoint, error) {
	rows, err := s.roDB().Query(`
		SELECT turn_id,
		       COALESCE(json_extract(item_json, '$.checkpointRef'), ''),
		       COALESCE(json_extract(item_json, '$.endCheckpointRef'), '')
		FROM timeline_rows
		WHERE agent_id = ? AND retired = 0 AND turn_id != ''
		  AND (instr(item_json, '"checkpointRef"') > 0 OR instr(item_json, '"endCheckpointRef"') > 0)
		ORDER BY seq ASC
	`, agentID)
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

// HasHandoffableTimelineRow reports whether agentID has at least one active timeline row that contributes to a chat-history handoff.
func (s *Store) HasHandoffableTimelineRow(agentID string) (bool, error) {
	var exists bool
	err := s.roDB().QueryRow(`
		SELECT EXISTS(
			SELECT 1 FROM timeline_rows
			WHERE agent_id = ? AND retired = 0 AND (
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
	`, agentID).Scan(&exists)
	return exists, err
}

// CloneTimeline copies srcAgentID's active (retired = 0) timeline rows up to maxSeq (all active rows when maxSeq <= 0)
// into dstAgentID inside a single SQLite transaction without unmarshaling or re-marshaling JSON in Go.
// It also clones the corresponding agent_search_text (triggering FTS5 indexing) and tool-sourced agent_files entries,
// preserving exact sequence remapping when srcAgentID has retired gaps or dstAgentID already has rows.
func (s *Store) CloneTimeline(srcAgentID, dstAgentID string, maxSeq int64) (int, error) {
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
			`SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE agent_id = ? AND retired = 0 AND seq <= ?`,
			srcAgentID, maxSeq,
		).Scan(&srcCount, &srcMaxSeq)
	} else {
		err = tx.QueryRow(
			`SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE agent_id = ? AND retired = 0`,
			srcAgentID,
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
		if cached, ok := s.cache.getTimelineMaxSeq(dstAgentID); ok {
			dstMaxSeq = cached
		} else if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE agent_id = ?`, dstAgentID).Scan(&dstMaxSeq); err != nil {
			return 0, err
		}
	} else if err := tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE agent_id = ?`, dstAgentID).Scan(&dstMaxSeq); err != nil {
		return 0, err
	}

	var dstWorkspaceID string
	dstEpoch := 1
	hasDstAgent := true
	err = tx.QueryRow(
		`SELECT workspace_id, COALESCE(CAST(json_extract(data, '$.epoch') AS INTEGER), 1) FROM agents WHERE id = ?`,
		dstAgentID,
	).Scan(&dstWorkspaceID, &dstEpoch)
	if errors.Is(err, sql.ErrNoRows) {
		hasDstAgent = false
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
				INSERT INTO timeline_rows(agent_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE agent_id = ? AND retired = 0 AND seq <= ?
				ORDER BY seq ASC
			`, dstAgentID, dstEpoch, tsNano, srcAgentID, maxSeq); err != nil {
				return 0, err
			}
			searchRes, err = tx.Exec(`
				INSERT INTO agent_search_text(agent_id, seq, kind, text, ts)
				SELECT ?, seq, kind, text, ?
				FROM agent_search_text
				WHERE agent_id = ? AND kind != ? AND seq <= ?
			`, dstAgentID, tsNano, srcAgentID, protocol.SearchKindTitle, maxSeq)
			if err != nil {
				return 0, err
			}
			if hasDstAgent {
				if _, err := tx.Exec(`
					INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, path, turn_seq, ?, source
					FROM agent_files
					WHERE agent_id = ? AND source = ? AND turn_seq <= ?
					ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
				`, dstAgentID, dstWorkspaceID, tsNano, srcAgentID, protocol.AgentFileSourceTool, maxSeq); err != nil {
					return 0, err
				}
			}
		} else {
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(agent_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE agent_id = ? AND retired = 0
				ORDER BY seq ASC
			`, dstAgentID, dstEpoch, tsNano, srcAgentID); err != nil {
				return 0, err
			}
			searchRes, err = tx.Exec(`
				INSERT INTO agent_search_text(agent_id, seq, kind, text, ts)
				SELECT ?, seq, kind, text, ?
				FROM agent_search_text
				WHERE agent_id = ? AND kind != ?
			`, dstAgentID, tsNano, srcAgentID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstAgent {
				if _, err := tx.Exec(`
					INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, path, turn_seq, ?, source
					FROM agent_files
					WHERE agent_id = ? AND source = ?
					ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
				`, dstAgentID, dstWorkspaceID, tsNano, srcAgentID, protocol.AgentFileSourceTool); err != nil {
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
					WHERE agent_id = ? AND retired = 0 AND seq <= ?
				)
				INSERT INTO agent_search_text(agent_id, seq, kind, text, ts)
				SELECT ?, m.dst_seq, s.kind, s.text, ?
				FROM mapped m
				JOIN agent_search_text s
				  ON s.agent_id = ? AND s.seq = m.src_seq AND s.kind != ?
			`, dstMaxSeq, srcAgentID, maxSeq, dstAgentID, tsNano, srcAgentID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstAgent {
				if _, err := tx.Exec(`
					WITH mapped AS (
						SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
						FROM timeline_rows
						WHERE agent_id = ? AND retired = 0 AND seq <= ?
					)
					INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, f.path, m.dst_seq, ?, f.source
					FROM mapped m
					JOIN agent_files f
					  ON f.agent_id = ? AND f.turn_seq = m.src_seq AND f.source = ?
					ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
				`, dstMaxSeq, srcAgentID, maxSeq, dstAgentID, dstWorkspaceID, tsNano, srcAgentID, protocol.AgentFileSourceTool); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(agent_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, ? + ROW_NUMBER() OVER (ORDER BY seq ASC), 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE agent_id = ? AND retired = 0 AND seq <= ?
				ORDER BY seq ASC
			`, dstAgentID, dstEpoch, dstMaxSeq, tsNano, srcAgentID, maxSeq); err != nil {
				return 0, err
			}
		} else {
			searchRes, err = tx.Exec(`
				WITH mapped AS (
					SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
					FROM timeline_rows
					WHERE agent_id = ? AND retired = 0
				)
				INSERT INTO agent_search_text(agent_id, seq, kind, text, ts)
				SELECT ?, m.dst_seq, s.kind, s.text, ?
				FROM mapped m
				JOIN agent_search_text s
				  ON s.agent_id = ? AND s.seq = m.src_seq AND s.kind != ?
			`, dstMaxSeq, srcAgentID, dstAgentID, tsNano, srcAgentID, protocol.SearchKindTitle)
			if err != nil {
				return 0, err
			}
			if hasDstAgent {
				if _, err := tx.Exec(`
					WITH mapped AS (
						SELECT seq AS src_seq, ? + ROW_NUMBER() OVER (ORDER BY seq ASC) AS dst_seq
						FROM timeline_rows
						WHERE agent_id = ? AND retired = 0
					)
					INSERT INTO agent_files(agent_id, workspace_id, path, turn_seq, ts, source)
					SELECT ?, ?, f.path, m.dst_seq, ?, f.source
					FROM mapped m
					JOIN agent_files f
					  ON f.agent_id = ? AND f.turn_seq = m.src_seq AND f.source = ?
					ON CONFLICT(agent_id, path, turn_seq) DO NOTHING
				`, dstMaxSeq, srcAgentID, dstAgentID, dstWorkspaceID, tsNano, srcAgentID, protocol.AgentFileSourceTool); err != nil {
					return 0, err
				}
			}
			if _, err := tx.Exec(`
				INSERT INTO timeline_rows(agent_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id)
				SELECT ?, ?, ? + ROW_NUMBER() OVER (ORDER BY seq ASC), 0, ?, item_json, item_type, turn_id, item_id
				FROM timeline_rows
				WHERE agent_id = ? AND retired = 0
				ORDER BY seq ASC
			`, dstAgentID, dstEpoch, dstMaxSeq, tsNano, srcAgentID); err != nil {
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
		s.cache.setTimelineMaxSeq(dstAgentID, lastSeq)
		s.cache.setTimelineHeadSeq(dstAgentID, lastSeq)
		s.cache.invalidateTimeline(dstAgentID)
		if searchInserted > 0 {
			s.cache.invalidateSearch()
		}
	}
	return srcCount, nil
}
