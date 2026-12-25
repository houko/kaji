//go:build !js

package agent

import (
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A provider can send its text a few letters at a time, while every broadcast and every save carries the whole row. So a row that grows is sent to the clients and saved at these paces, and at once where something else follows the text.
const (
	textSendInterval = 40 * time.Millisecond
	textSaveInterval = 500 * time.Millisecond
)

// streamedText is a reasoning or reply row that provider text goes to.
type streamedText struct {
	row             *protocol.TimelineRow
	unsent          string // the end of the row's text the clients do not have
	unsaved         bool
	sentAt, savedAt time.Time
}

// appendTextLocked adds text to t, opening a row of type typ when there is none.
func (s *managerSink) appendTextLocked(t *streamedText, typ protocol.TimelineItemType, idPrefix, text string) {
	if text == "" {
		return
	}
	if t.row == nil {
		s.passOnTextLocked(true)
		row, err := s.addRowLocked(protocol.TimelineItem{Type: typ, ID: idPrefix + uuid.NewString()[:8], TurnID: s.turnID, Text: text, Streaming: true})
		if err != nil {
			return
		}
		*t = streamedText{row: &row, unsent: text, savedAt: time.Now()}
		s.updateLastSeq(row.Sequence)
	} else {
		t.row.Item.Text += text
		t.unsent += text
		t.unsaved = true
	}
	// Nothing ends the text of a turn that is over, so it does not wait.
	s.passOnTextLocked(s.over)
}

// passOnTextLocked sends and saves the text that is due, or all of it, and comes back for the rest.
func (s *managerSink) passOnTextLocked(all bool) {
	now := time.Now()
	wait := time.Duration(-1)
	due := func(since time.Time, interval time.Duration) bool {
		left := interval - now.Sub(since)
		if all || left <= 0 {
			return true
		}
		if wait < 0 || left < wait {
			wait = left
		}
		return false
	}
	for _, t := range []*streamedText{&s.reasoningText, &s.assistantText} {
		if t.unsaved && due(t.savedAt, textSaveInterval) {
			t.unsaved, t.savedAt = false, now
			_ = s.mgr.store.UpdateTimelineRow(*t.row)
		}
		if t.unsent != "" && due(t.sentAt, textSendInterval) {
			row, text := *t.row, t.unsent
			t.unsent, t.sentAt = "", now
			s.mgr.broadcastStream(protocol.AgentStreamEvent{
				Type:      protocol.StreamTimeline,
				AgentID:   s.agentID,
				TurnID:    s.turnID,
				Row:       &row,
				Delta:     s.newTextLocked(&row, text),
				Timestamp: now.UTC(),
			})
		}
	}
	switch {
	case wait < 0:
		if s.textTimer != nil {
			s.textTimer.Stop()
		}
	case s.textTimer == nil:
		s.textTimer = time.AfterFunc(wait, func() { s.passOnText(false) })
	default:
		s.textTimer.Reset(wait)
	}
}

func (s *managerSink) passOnText(all bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passOnTextLocked(all)
}

// leave passes on everything the turn wrote so far when it goes on without this daemon.
func (s *managerSink) leave() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.over = true
	s.doing.stop()
	s.passOnTextLocked(true)
}

// saveText saves the text the agent's turn wrote so far, so what is read from the store is what the clients have.
func (m *Manager) saveText(agentID string) {
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	la.mu.Lock()
	sink := la.sink
	la.mu.Unlock()
	if sink != nil {
		sink.passOnText(true)
	}
}

// SaveText saves the text every running turn wrote so far. The daemon calls it before it closes the store.
func (m *Manager) SaveText() {
	for _, a := range m.List("", true) {
		m.saveText(a.ID)
	}
}
