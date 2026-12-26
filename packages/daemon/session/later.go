//go:build !js

package session

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// laterLook is the longest time until the next look at the clock. A timer stands still while the machine sleeps, so one set for the whole wait would send a message late by the hours slept.
	laterLook = 30 * time.Second
	// laterStartDelay lets the daemon finish starting before it sends what came due while it was down.
	laterStartDelay = 2 * time.Second
)

// AddLater keeps a message until its time and sends it then, as if the user pressed Send at that moment.
func (m *Manager) AddLater(req protocol.LaterAddRequest) (protocol.SessionSnapshot, error) {
	now := time.Now()
	if err := req.Validate(now); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return m.editLater(req.SessionID, func(la *liveSession) error {
		switch {
		case la.snap.Archived:
			return errors.New("session is archived")
		case la.snap.Status == protocol.SessionStatusClosed:
			return errors.New("session is closed")
		case len(la.snap.LaterMessages) >= protocol.MaxLaterMessages:
			return fmt.Errorf("a session keeps at most %d messages for later", protocol.MaxLaterMessages)
		}
		if err := movePromptErrLocked(la); err != nil {
			return err
		}
		// Snapshots handed out earlier share the slice, so it is replaced and never changed.
		next := append(slices.Clone(la.snap.LaterMessages), protocol.LaterMessage{
			ID: "later-" + uuid.NewString()[:8], Text: req.Text, Attachments: req.Attachments, SendAt: req.SendAt.UTC(), CreatedAt: now.UTC(),
		})
		slices.SortStableFunc(next, func(a, b protocol.LaterMessage) int { return a.SendAt.Compare(b.SendAt) })
		la.snap.LaterMessages = next
		return nil
	})
}

// ChangeLater sends a waiting message now or withdraws it.
func (m *Manager) ChangeLater(req protocol.LaterChangeRequest) (protocol.SessionSnapshot, error) {
	switch req.Action {
	case protocol.LaterWithdraw:
		return m.editLater(req.SessionID, func(la *liveSession) error {
			if !la.dropLaterLocked(req.MessageID) {
				return fmt.Errorf("message %q is not waiting", req.MessageID)
			}
			return nil
		})
	case protocol.LaterSendNow:
		la, ok := m.lookup(req.SessionID)
		if !ok {
			return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
		}
		la.mu.Lock()
		i := laterIndex(la.snap.LaterMessages, req.MessageID)
		var msg protocol.LaterMessage
		if i >= 0 {
			msg = la.snap.LaterMessages[i]
		}
		la.mu.Unlock()
		if i < 0 {
			return protocol.SessionSnapshot{}, fmt.Errorf("message %q is not waiting", req.MessageID)
		}
		return m.sendLater(req.SessionID, msg)
	}
	return protocol.SessionSnapshot{}, fmt.Errorf("unknown action %q", req.Action)
}

// sendLater sends msg and takes it off the waiting ones. The message goes first and carries its own ID, so a daemon that stops between the two steps repeats a send that the receipt of the first one turns into nothing.
func (m *Manager) sendLater(sessionID string, msg protocol.LaterMessage) (protocol.SessionSnapshot, error) {
	if _, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: msg.Text, Attachments: msg.Attachments, ClientMessageID: msg.ID}, nil); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return m.editLater(sessionID, func(la *liveSession) error {
		la.dropLaterLocked(msg.ID)
		return nil
	})
}

// checkLater sends the messages whose time has come, the earliest first. One that cannot be sent keeps its place with the reason.
func (m *Manager) checkLater(sessionID string) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return
	}
	now := time.Now()
	la.mu.Lock()
	if la.sendingLater || la.snap.Archived || la.deleted {
		la.mu.Unlock()
		return
	}
	// No timer runs until the end of this check, as one would find the same messages still due.
	la.sendingLater = true
	due := slices.Clone(la.snap.LaterMessages)
	la.mu.Unlock()
	due = slices.DeleteFunc(due, func(msg protocol.LaterMessage) bool { return msg.Error != "" || msg.SendAt.After(now) })
	wait := time.Duration(0)
	for _, msg := range due {
		la.mu.Lock()
		withdrawn := laterIndex(la.snap.LaterMessages, msg.ID) < 0
		la.mu.Unlock()
		if withdrawn {
			continue
		}
		_, err := m.sendLater(sessionID, msg)
		if err == nil {
			continue
		}
		log.Printf("session %s: message %s for %s was not sent: %v", sessionID, msg.ID, msg.SendAt.Format(time.RFC3339), err)
		if _, err := m.editLater(sessionID, func(la *liveSession) error {
			if i := laterIndex(la.snap.LaterMessages, msg.ID); i >= 0 {
				next := slices.Clone(la.snap.LaterMessages)
				next[i].Error = err.Error()
				la.snap.LaterMessages = next
			}
			return nil
		}); err != nil {
			// The store does not take the change, so the message is still due; look again in a while and not at once.
			wait = laterLook
		}
	}
	la.mu.Lock()
	la.sendingLater = false
	m.armLaterLocked(la, wait)
	la.mu.Unlock()
}

// editLater changes a session's waiting messages, saves and sends the session, and sets the clock for what waits now.
func (m *Manager) editLater(sessionID string, edit func(la *liveSession) error) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	before := la.snap.LaterMessages
	err := edit(la)
	if err == nil && la.deleted {
		err = fmt.Errorf("session %q not found", sessionID)
	}
	if err == nil {
		var saved protocol.SessionSnapshot
		if saved, err = m.store.SaveSession(la.snap); err == nil {
			la.snap = saved
		}
	}
	if err != nil {
		la.snap.LaterMessages = before
	}
	m.armLaterLocked(la, 0)
	snap := la.snap
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(snap)
	return snap, nil
}

// armLaterLocked sets the timer for the next message of la that waits for its time, no sooner than after wait. An archived session keeps its messages and sends none. Caller holds la.mu.
func (m *Manager) armLaterLocked(la *liveSession, wait time.Duration) {
	if la.laterTimer != nil {
		la.laterTimer.Stop()
		la.laterTimer = nil
	}
	if la.snap.Archived || la.deleted || la.sendingLater {
		return
	}
	i := slices.IndexFunc(la.snap.LaterMessages, func(msg protocol.LaterMessage) bool { return msg.Error == "" })
	if i < 0 {
		return
	}
	id := la.snap.ID
	wait = max(wait, min(time.Until(la.snap.LaterMessages[i].SendAt), laterLook))
	la.laterTimer = time.AfterFunc(wait, func() { m.checkLater(id) })
}

// rearmLater goes on waiting for the messages kept before a daemon restart.
func (m *Manager) rearmLater() {
	for _, la := range m.sessions {
		la.mu.Lock()
		m.armLaterLocked(la, laterStartDelay)
		la.mu.Unlock()
	}
}

func (la *liveSession) dropLaterLocked(id string) bool {
	i := laterIndex(la.snap.LaterMessages, id)
	if i < 0 {
		return false
	}
	la.snap.LaterMessages = slices.Concat(la.snap.LaterMessages[:i], la.snap.LaterMessages[i+1:])
	return true
}

func laterIndex(msgs []protocol.LaterMessage, id string) int {
	return slices.IndexFunc(msgs, func(msg protocol.LaterMessage) bool { return msg.ID == id })
}
