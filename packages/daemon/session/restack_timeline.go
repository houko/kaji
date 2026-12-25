//go:build !js

package session

import (
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AppendRestackTimeline appends the card of a verified restack to its session's timeline, in the restack turn r.TurnID that already ended, and streams it to clients.
func (m *Manager) AppendRestackTimeline(r protocol.Restack) (protocol.TimelineRow, error) {
	m.mu.RLock()
	la, ok := m.sessions[r.SessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.TimelineRow{}, fmt.Errorf("session %q not found", r.SessionID)
	}
	item := restackItem(r)
	la.mu.Lock()
	epoch := la.snap.Epoch
	la.mu.Unlock()
	row, err := m.store.AppendTimelineRow(r.SessionID, epoch, item)
	if err != nil {
		return protocol.TimelineRow{}, err
	}
	la.mu.Lock()
	if row.Sequence > la.snap.LastSequence {
		la.snap.LastSequence = row.Sequence
	}
	saved, serr := m.store.SaveSession(la.snap)
	if serr == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if serr == nil {
		m.broadcastUpdate(saved)
	}
	m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: r.SessionID, TurnID: r.TurnID, Row: &row, Timestamp: row.Timestamp})
	return row, nil
}

// UpdateRestackTimeline rewrites the restack card at r.RowSequence with r, after the user reset or kept a mismatched rewrite, and streams the change.
func (m *Manager) UpdateRestackTimeline(r protocol.Restack) error {
	if r.RowSequence == 0 {
		return nil
	}
	rows, _, _, err := m.store.FetchTimeline(r.SessionID, r.RowSequence-1, 1, false)
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].Sequence != r.RowSequence || rows[0].Item.Type != protocol.TimelineRestack {
		// A rewind retired the card; there is nothing left to update.
		return nil
	}
	row := rows[0]
	row.Item = restackItem(r)
	if err := m.store.UpdateTimelineRow(row); err != nil {
		return err
	}
	m.invalidateTimelineView(r.SessionID)
	m.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: r.SessionID, TurnID: r.TurnID, Row: &row, Timestamp: time.Now().UTC()})
	return nil
}

func restackItem(r protocol.Restack) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineRestack, ID: "restack-card-" + r.ID, TurnID: r.TurnID, Restack: &r}
}
