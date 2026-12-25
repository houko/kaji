//go:build !js

package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// migrateProviderSubagents creates the per-subagent timeline table. Subagent descriptors live on the parent's AgentSnapshot; only their transcripts need their own rows.
func (s *Store) migrateProviderSubagents() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS provider_subagent_rows (
	parent_agent_id TEXT NOT NULL,
	subagent_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	item_id TEXT NOT NULL DEFAULT '',
	ts INTEGER NOT NULL,
	item_json TEXT NOT NULL,
	PRIMARY KEY (parent_agent_id, subagent_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_provider_subagent_rows_item ON provider_subagent_rows(parent_agent_id, subagent_id, item_id);
`)
	return err
}

// UpsertProviderSubagentRow appends an entry to a provider subagent's timeline, or replaces the earlier entry with the same non-empty item ID in place (keeping its sequence).
func (s *Store) UpsertProviderSubagentRow(parentAgentID, subagentID string, item protocol.TimelineItem) (protocol.TimelineRow, error) {
	b, err := json.Marshal(item)
	if err != nil {
		return protocol.TimelineRow{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if item.ID != "" {
		var seq, ts int64
		err := s.db.QueryRow(`SELECT seq, ts FROM provider_subagent_rows WHERE parent_agent_id = ? AND subagent_id = ? AND item_id = ?`, parentAgentID, subagentID, item.ID).Scan(&seq, &ts)
		if err == nil {
			if _, err := s.db.Exec(`UPDATE provider_subagent_rows SET item_json = ? WHERE parent_agent_id = ? AND subagent_id = ? AND seq = ?`, string(b), parentAgentID, subagentID, seq); err != nil {
				return protocol.TimelineRow{}, err
			}
			return protocol.TimelineRow{AgentID: parentAgentID, Epoch: 1, Sequence: seq, Timestamp: time.Unix(0, ts).UTC(), Item: item}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return protocol.TimelineRow{}, err
		}
	}
	var maxSeq int64
	if s.cache != nil {
		if cached, ok := s.cache.getSubagentMaxSeq(parentAgentID, subagentID); ok {
			maxSeq = cached
		} else if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_agent_id = ? AND subagent_id = ?`, parentAgentID, subagentID).Scan(&maxSeq); err != nil {
			return protocol.TimelineRow{}, err
		}
	} else if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_agent_id = ? AND subagent_id = ?`, parentAgentID, subagentID).Scan(&maxSeq); err != nil {
		return protocol.TimelineRow{}, err
	}
	row := protocol.TimelineRow{AgentID: parentAgentID, Epoch: 1, Sequence: maxSeq + 1, Timestamp: now, Item: item}
	_, err = s.db.Exec(`INSERT INTO provider_subagent_rows(parent_agent_id, subagent_id, seq, item_id, ts, item_json) VALUES (?, ?, ?, ?, ?, ?)`,
		parentAgentID, subagentID, row.Sequence, item.ID, now.UnixNano(), string(b))
	if err == nil && s.cache != nil {
		s.cache.setSubagentMaxSeq(parentAgentID, subagentID, row.Sequence)
	}
	return row, err
}

// FetchProviderSubagentTimeline pages a provider subagent's timeline after afterSeq.
func (s *Store) FetchProviderSubagentTimeline(parentAgentID, subagentID string, afterSeq int64, limit int) ([]protocol.TimelineRow, bool, int64, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.roDB().Query(`SELECT seq, ts, item_json FROM provider_subagent_rows WHERE parent_agent_id = ? AND subagent_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`,
		parentAgentID, subagentID, afterSeq, limit+1)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	out := make([]protocol.TimelineRow, 0, min(limit+1, 64))
	for rows.Next() {
		r := protocol.TimelineRow{AgentID: parentAgentID, Epoch: 1}
		var tsNano int64
		var itemJSON []byte
		if err := rows.Scan(&r.Sequence, &tsNano, &itemJSON); err != nil {
			return nil, false, 0, err
		}
		r.Timestamp = time.Unix(0, tsNano).UTC()
		if err := json.Unmarshal(itemJSON, &r.Item); err != nil {
			return nil, false, 0, err
		}
		out = append(out, r)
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
		if cached, ok := s.cache.getSubagentMaxSeq(parentAgentID, subagentID); ok {
			return out, hasMore, cached, nil
		}
	}
	if err := s.roDB().QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM provider_subagent_rows WHERE parent_agent_id = ? AND subagent_id = ?`, parentAgentID, subagentID).Scan(&lastSeq); err != nil {
		return nil, false, 0, err
	}
	if s.cache != nil {
		s.cache.setSubagentMaxSeq(parentAgentID, subagentID, lastSeq)
	}
	return out, hasMore, lastSeq, nil
}

// DeleteProviderSubagentRows removes every provider subagent transcript owned by a parent agent.
func (s *Store) DeleteProviderSubagentRows(parentAgentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM provider_subagent_rows WHERE parent_agent_id = ?`, parentAgentID); err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.deleteSubagentParent(parentAgentID)
	}
	return nil
}
