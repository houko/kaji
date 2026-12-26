//go:build !js

package session

import (
	"errors"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errChecksNotReady = errors.New("the session works or waits for something")

// checksReadyLocked reports whether the session is at rest: it neither works nor waits for the user, a queued prompt, its goal or a usage limit. A prompt taken from the queue that has not started its turn yet still counts as queued. Caller holds la.mu.
func (la *liveSession) checksReadyLocked() bool {
	if g := la.snap.Goal; g != nil && (g.Status == protocol.GoalActive || g.Status == protocol.GoalUsageLimited) {
		return false
	}
	return !la.moving && la.handover == nil && la.goalCanStartLocked()
}

// ReadyForChecks reports whether SendFailedChecks would start a turn of the session now.
func (m *Manager) ReadyForChecks(sessionID string) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	if _, asked := m.OpenParentQuestion(sessionID); asked || m.waitsForLock(sessionID) {
		return false
	}
	limits := m.limitConfig()
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.checksReadyLocked() && !m.turnsHeldLocked(la) && la.limitHoldLocked(limits) == nil
}

func checksSource(event, name string) *protocol.SessionMessageSource {
	return &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindChecks, Title: name, Event: event}
}

// SendFailedChecks starts a turn of the session with text about the failed checks of the change request called name. A session that works or waits gets nothing, not even in its queue, because the checks may be of an old commit by the time the queue moves.
func (m *Manager) SendFailedChecks(sessionID, name, text string) error {
	if !m.ReadyForChecks(sessionID) {
		return errChecksNotReady
	}
	_, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text}, checksSource(protocol.SessionNotificationChecksFailed, name))
	return err
}

// NoteChecksGivenUp says in the conversation that the failed checks of the change request called name start the session no more.
func (m *Manager) NoteChecksGivenUp(sessionID, name, text string) error {
	item := sourcedMessageItem(protocol.TimelineItem{ID: "checks-" + uuid.NewString()[:8], Text: text}, checksSource(protocol.SessionNotificationChecksGivenUp, name))
	_, err := m.appendLiveTimelineItem(sessionID, item)
	return err
}
