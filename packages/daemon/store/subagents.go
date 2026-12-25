//go:build !js

package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// migrateProviderSubagents creates the per-subagent timeline table. Subagent descriptors live on the parent's SessionSnapshot; only their transcripts need their own rows.
func (s *Store) migrateProviderSubagents() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS provider_subagent_rows (
	parent_session_id TEXT NOT NULL,
	subagent_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	item_id TEXT NOT NULL DEFAULT '',
	ts INTEGER NOT NULL,
	item_json TEXT NOT NULL,
	PRIMARY KEY (parent_session_id, subagent_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_provider_subagent_rows_item ON provider_subagent_rows(parent_session_id, subagent_id, item_id);
`)
	return err
}

// UpsertProviderSubagentRow appends an entry to a provider subagent's timeline, or replaces the earlier entry with the same non-empty item ID in place (keeping its sequence).
func (s *Store) UpsertProviderSubagentRow(parentSessionID, subagentID string, item protocol.TimelineItem) (protocol.TimelineRow, error) {
	bp := getTimelineJSONBuf()
	b, err := marshalTimelineItemBuf((*bp)[:0], &item)
	if err != nil {
		putTimelineJSONBuf(bp)
		return protocol.TimelineRow{}, err
	}
	*bp = b
	defer putTimelineJSONBuf(bp)
	jsonStr := bytesToString(b)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if item.ID != "" {
		var seq, ts int64
		err := s.db.QueryRow(`SELECT seq, ts FROM provider_subagent_rows WHERE parent_session_id = ? AND subagent_id = ? AND item_id = ?`, parentSessionID, subagentID, item.ID).Scan(&seq, &ts)
		if err == nil {
			if _, err := s.db.Exec(`UPDATE provider_subagent_rows SET item_json = ? WHERE parent_session_id = ? AND subagent_id = ? AND seq = ?`, jsonStr, parentSessionID, subagentID, seq); err != nil {
				return protocol.TimelineRow{}, err
			}
			return protocol.TimelineRow{SessionID: parentSessionID, Epoch: 1, Sequence: seq, Timestamp: time.Unix(0, ts).UTC(), Item: item}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return protocol.TimelineRow{}, err
		}
	}
	var maxSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getSubagentMaxSeq(parentSessionID, subagentID); ok {
			maxSeq = cached
		} else if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_session_id = ? AND subagent_id = ?`, parentSessionID, subagentID).Scan(&maxSeq); err != nil {
			return protocol.TimelineRow{}, err
		}
	} else if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_session_id = ? AND subagent_id = ?`, parentSessionID, subagentID).Scan(&maxSeq); err != nil {
		return protocol.TimelineRow{}, err
	}
	row := protocol.TimelineRow{SessionID: parentSessionID, Epoch: 1, Sequence: maxSeq + 1, Timestamp: now, Item: item}
	_, err = s.db.Exec(`INSERT INTO provider_subagent_rows(parent_session_id, subagent_id, seq, item_id, ts, item_json) VALUES (?, ?, ?, ?, ?, ?)`,
		parentSessionID, subagentID, row.Sequence, item.ID, now.UnixNano(), jsonStr)
	if err == nil && s.cache != nil {
		s.cache.setSubagentMaxSeq(parentSessionID, subagentID, row.Sequence)
	}
	return row, err
}

// FetchProviderSubagentTimeline pages a provider subagent's timeline after afterSeq.
func (s *Store) FetchProviderSubagentTimeline(parentSessionID, subagentID string, afterSeq int64, limit int) ([]protocol.TimelineRow, bool, int64, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.roDB().Query(`SELECT seq, ts, item_json FROM provider_subagent_rows WHERE parent_session_id = ? AND subagent_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`,
		parentSessionID, subagentID, afterSeq, limit+1)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	out := make([]protocol.TimelineRow, 0, min(limit+1, 64))
	var itemJSON string
	var slab detailSlab
	for rows.Next() {
		out = append(out, protocol.TimelineRow{SessionID: parentSessionID, Epoch: 1})
		r := &out[len(out)-1]
		var tsNano int64
		if err := rows.Scan(&r.Sequence, &tsNano, &itemJSON); err != nil {
			return nil, false, 0, err
		}
		r.Timestamp = time.Unix(0, tsNano).UTC()
		if err := unmarshalTimelineItemFast(itemJSON, &r.Item, &slab); err != nil {
			return nil, false, 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, 0, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	var lastSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getSubagentMaxSeq(parentSessionID, subagentID); ok {
			return out, hasMore, cached, nil
		}
	}
	if err := s.roDB().QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_session_id = ? AND subagent_id = ?`, parentSessionID, subagentID).Scan(&lastSeq); err != nil {
		return nil, false, 0, err
	}
	if s.cache != nil {
		s.cache.setSubagentMaxSeq(parentSessionID, subagentID, lastSeq)
	}
	return out, hasMore, lastSeq, nil
}

// DeleteProviderSubagentRows removes every provider subagent transcript owned by a parent session.
func (s *Store) DeleteProviderSubagentRows(parentSessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM provider_subagent_rows WHERE parent_session_id = ?`, parentSessionID); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteSubagentParent(parentSessionID)
	}
	return nil
}
