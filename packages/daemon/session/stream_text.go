//go:build !js

package session

import (
	"strings"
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
	textBuf         strings.Builder
	sentLen         int
	deltaCount      int
	unsaved         bool
	sentAt, savedAt time.Time
}

// syncRowText materializes the accumulated builder text onto row.Item.Text only when it changed.
func (t *streamedText) syncRowText() {
	if t.row != nil && len(t.row.Item.Text) != t.textBuf.Len() {
		t.row.Item.Text = t.textBuf.String()
	}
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
		*t = streamedText{row: &row, savedAt: time.Now()}
		t.textBuf.Grow(max(len(text), 256))
		t.textBuf.WriteString(text)
		s.updateLastSeq(row.Sequence)
	} else {
		t.textBuf.WriteString(text)
		t.unsaved = true
		if !s.over && s.timerActive {
			t.deltaCount++
			if t.deltaCount&63 != 0 {
				return
			}
		}
	}
	// Nothing ends the text of a turn that is over, so it does not wait.
	s.passOnTextLocked(s.over)
}

// passOnTextLocked sends and saves the text that is due, or all of it, and comes back for the rest.
func (s *managerSink) passOnTextLocked(all bool) {
	s.passOnTextWithSaveLocked(all, true, true)
}

// passOnTextWithSaveLocked is passOnTextLocked with per-track save control so callers that
// immediately save the finalized row with Streaming=false avoid writing and FTS-indexing it twice.
func (s *managerSink) passOnTextWithSaveLocked(all, saveReasoning, saveAssistant bool) {
	now := time.Now()
	var earliestDue time.Time
	due := func(since time.Time, interval time.Duration) bool {
		if all {
			return true
		}
		target := since.Add(interval)
		if !now.Before(target) {
			return true
		}
		if earliestDue.IsZero() || target.Before(earliestDue) {
			earliestDue = target
		}
		return false
	}
	tracks := [2]struct {
		t    *streamedText
		save bool
	}{
		{&s.reasoningText, saveReasoning},
		{&s.assistantText, saveAssistant},
	}
	for _, tr := range tracks {
		t := tr.t
		if tr.save && t.unsaved && due(t.savedAt, textSaveInterval) {
			t.syncRowText()
			t.unsaved, t.savedAt = false, now
			_ = s.mgr.store.UpdateTimelineRow(*t.row)
			s.mgr.invalidateTimelineView(s.sessionID)
		}
		if t.row != nil && t.textBuf.Len() > t.sentLen && due(t.sentAt, textSendInterval) {
			t.syncRowText()
			row := *t.row
			text := row.Item.Text[t.sentLen:]
			t.sentLen = len(row.Item.Text)
			t.sentAt = now
			s.mgr.broadcastStream(protocol.SessionStreamEvent{
				Type:      protocol.StreamTimeline,
				SessionID: s.sessionID,
				TurnID:    s.turnID,
				Row:       &row,
				Delta:     s.newTextLocked(&row, text),
				Timestamp: now.UTC(),
			})
		}
	}
	if earliestDue.IsZero() {
		if s.timerActive && s.textTimer != nil {
			s.textTimer.Stop()
			s.timerActive = false
		}
		return
	}
	// Avoid resetting the timer on every token when it is already armed for this or an earlier deadline.
	if s.timerActive && !earliestDue.Before(s.timerDue) {
		return
	}
	wait := max(earliestDue.Sub(now), 0)
	s.timerActive = true
	s.timerDue = earliestDue
	if s.textTimer == nil {
		s.textTimer = time.AfterFunc(wait, s.onTextTimer)
	} else {
		s.textTimer.Reset(wait)
	}
}

func (s *managerSink) onTextTimer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.timerActive = false
	s.passOnTextLocked(false)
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
	s.passOnTextLocked(true)
}

// saveText saves the text the session's turn wrote so far, so what is read from the store is what the clients have.
func (m *Manager) saveText(sessionID string) {
	la, ok := m.lookup(sessionID)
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
