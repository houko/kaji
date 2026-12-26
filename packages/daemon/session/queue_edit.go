//go:build !js

package session

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// QueueEntry is one queued message as an orchestrating session sees it.
type QueueEntry struct {
	ID              string    `json:"id"`
	Position        int       `json:"position"`
	Text            string    `json:"text"`
	SourceSessionID string    `json:"sourceSessionId,omitempty"`
	Attachments     int       `json:"attachments,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
}

// QueueView is a session's queue as one caller may see and edit it. The session's parent and external clients see every message; another session sees only the messages it sent, at their real positions.
type QueueView struct {
	SessionID string                 `json:"sessionId"`
	Status    protocol.SessionStatus `json:"status"`
	Length    int                    `json:"length"`
	Messages  []QueueEntry           `json:"messages"`
}

// QueueChangedError reports that a queue edit no longer matches the session's queue: a message was dispatched, withdrawn or moved since the caller read it. Queue is the current queue so the caller can retry against it.
type QueueChangedError struct {
	Reason string
	Queue  QueueView
}

func (e *QueueChangedError) Error() string {
	return "QUEUE_CHANGED: " + e.Reason
}

// canEditQueued reports whether callerID may change one queued message of session: external clients ("") and the session's parent manage the whole queue; any other session only the messages it sent.
func canEditQueued(session protocol.SessionSnapshot, q protocol.QueuedMessage, callerID string) bool {
	return callerID == "" || session.ParentSessionID == callerID || (q.Source != nil && q.Source.SessionID == callerID)
}

func queueEntry(q protocol.QueuedMessage, pos int) QueueEntry {
	e := QueueEntry{ID: q.ID, Position: pos, Text: q.Text, Attachments: len(q.Attachments), CreatedAt: q.CreatedAt}
	if q.Source != nil {
		e.SourceSessionID = q.Source.SessionID
	}
	return e
}

// ViewQueue returns snap's queue as callerID may see it.
func ViewQueue(snap protocol.SessionSnapshot, callerID string) QueueView {
	v := QueueView{SessionID: snap.ID, Status: snap.Status, Length: len(snap.QueuedMessages), Messages: []QueueEntry{}}
	for i, q := range snap.QueuedMessages {
		if canEditQueued(snap, q, callerID) {
			v.Messages = append(v.Messages, queueEntry(q, i))
		}
	}
	return v
}

func queueIndex(queue []protocol.QueuedMessage, id string) int {
	for i, q := range queue {
		if q.ID == id {
			return i
		}
	}
	return -1
}

func queueChanged(snap protocol.SessionSnapshot, callerID, reason string) error {
	return &QueueChangedError{Reason: reason, Queue: ViewQueue(snap, callerID)}
}

// checkQueued finds messageID in snap's queue and checks that callerID may edit it.
func checkQueued(snap protocol.SessionSnapshot, callerID, messageID string) (int, error) {
	i := queueIndex(snap.QueuedMessages, messageID)
	if i < 0 {
		return -1, queueChanged(snap, callerID, fmt.Sprintf("queued message %q is no longer waiting (dispatched or withdrawn); re-read the queue", messageID))
	}
	if !canEditQueued(snap, snap.QueuedMessages[i], callerID) {
		return -1, fmt.Errorf("queued message %q was sent by someone else; only the session's parent or the message's sender can change it", messageID)
	}
	return i, nil
}

// QueueFor returns sessionID's queue as callerID may see it.
func (m *Manager) QueueFor(sessionID, callerID string) (QueueView, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return QueueView{}, fmt.Errorf("session %q not found", sessionID)
	}
	return ViewQueue(snap, callerID), nil
}

// editQueue replaces sessionID's queue with what fn returns, under the session lock, then saves and broadcasts the session. fn must build a new slice rather than modify the one it reads.
func (m *Manager) editQueue(sessionID string, fn func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error)) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	saved, err := m.editQueueLocked(la, fn)
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// editQueueLocked is editQueue without the broadcast. Caller holds la.mu.
func (m *Manager) editQueueLocked(la *liveSession, fn func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error)) (protocol.SessionSnapshot, error) {
	next, err := fn(la.snap)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	candidate := la.snap
	candidate.QueuedMessages = next
	saved, err := m.store.SaveSession(candidate)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la.snap = saved
	return saved, nil
}

// withdrawQueued takes the message find names out of sessionID's queue for good and tells its waiting sender (see WaitForQueuedMessage).
func (m *Manager) withdrawQueued(sessionID, messageID string, find func(snap protocol.SessionSnapshot) (int, error)) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	saved, err := m.editQueueLocked(la, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		i, err := find(snap)
		if err != nil {
			return nil, err
		}
		next := make([]protocol.QueuedMessage, 0, len(snap.QueuedMessages)-1)
		next = append(next, snap.QueuedMessages[:i]...)
		return append(next, snap.QueuedMessages[i+1:]...), nil
	})
	if err == nil {
		// Under the same lock, so a waiter that misses the message in the queue can tell that it did not run.
		close(la.withdrawnLocked(messageID))
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// withdrawnLocked returns the channel that closes when the queued message is withdrawn. Caller holds la.mu.
func (la *liveSession) withdrawnLocked(messageID string) chan struct{} {
	ch, ok := la.withdrawn[messageID]
	if !ok {
		if la.withdrawn == nil {
			la.withdrawn = map[string]chan struct{}{}
		}
		ch = make(chan struct{})
		la.withdrawn[messageID] = ch
	}
	return ch
}

// UpdateQueuedMessage replaces the text of a message that is still waiting; it keeps its position and ID.
func (m *Manager) UpdateQueuedMessage(sessionID, callerID, messageID, text string) (protocol.SessionSnapshot, error) {
	if strings.TrimSpace(text) == "" {
		return protocol.SessionSnapshot{}, errors.New("text is required")
	}
	return m.editQueue(sessionID, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		i, err := checkQueued(snap, callerID, messageID)
		if err != nil {
			return nil, err
		}
		next := append([]protocol.QueuedMessage(nil), snap.QueuedMessages...)
		next[i].Text = text
		next[i].Source = editedSource(next[i].Source)
		return next, nil
	})
}

// editedSource is the source of a waiting message whose text was edited: it says more than which turn ended or which permission is asked for, so neither the end of a wait for that turn nor the answer to that request may withdraw it.
func editedSource(src *protocol.SessionMessageSource) *protocol.SessionMessageSource {
	if src == nil || src.TurnID == "" && src.RequestID == "" {
		return src
	}
	edited := *src
	edited.TurnID, edited.RequestID = "", ""
	return &edited
}

// WithdrawQueuedMessage removes a waiting message on behalf of callerID.
func (m *Manager) WithdrawQueuedMessage(sessionID, callerID, messageID string) (protocol.SessionSnapshot, error) {
	return m.withdrawQueued(sessionID, messageID, func(snap protocol.SessionSnapshot) (int, error) {
		return checkQueued(snap, callerID, messageID)
	})
}

// MoveQueuedMessage moves a waiting message to position (0 is next to run), clamped to the queue.
func (m *Manager) MoveQueuedMessage(sessionID, callerID, messageID string, position int) (protocol.SessionSnapshot, error) {
	return m.editQueue(sessionID, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		i, err := checkQueued(snap, callerID, messageID)
		if err != nil {
			return nil, err
		}
		position = max(0, min(position, len(snap.QueuedMessages)-1))
		rest := make([]protocol.QueuedMessage, 0, len(snap.QueuedMessages)-1)
		rest = append(rest, snap.QueuedMessages[:i]...)
		rest = append(rest, snap.QueuedMessages[i+1:]...)
		next := make([]protocol.QueuedMessage, 0, len(snap.QueuedMessages))
		next = append(next, rest[:position]...)
		next = append(next, snap.QueuedMessages[i])
		return append(next, rest[position:]...), nil
	})
}

// MergeQueuedMessages joins adjacent waiting messages, listed in queue order, into the earliest one: it keeps that message's ID, position and sender, and never reorders the queue. Anything else leaves the queue untouched and returns a QueueChangedError.
func (m *Manager) MergeQueuedMessages(sessionID, callerID string, messageIDs []string) (protocol.SessionSnapshot, error) {
	if len(messageIDs) < 2 {
		return protocol.SessionSnapshot{}, errors.New("merge needs at least two queued message IDs")
	}
	seen := make(map[string]bool, len(messageIDs))
	for _, id := range messageIDs {
		if seen[id] {
			return protocol.SessionSnapshot{}, fmt.Errorf("queued message %q is listed twice", id)
		}
		seen[id] = true
	}
	return m.editQueue(sessionID, func(snap protocol.SessionSnapshot) ([]protocol.QueuedMessage, error) {
		first := -1
		for n, id := range messageIDs {
			i, err := checkQueued(snap, callerID, id)
			if err != nil {
				return nil, err
			}
			if n == 0 {
				first = i
			} else if i != first+n {
				return nil, queueChanged(snap, callerID, "the messages are not adjacent in queue order; re-read the queue and list adjacent IDs from first to last")
			}
		}
		merged := snap.QueuedMessages[first]
		texts := make([]string, 0, len(messageIDs))
		var attachments []protocol.SessionAttachment
		for _, q := range snap.QueuedMessages[first : first+len(messageIDs)] {
			texts = append(texts, strings.TrimSpace(q.Text))
			attachments = append(attachments, q.Attachments...)
		}
		merged.Text = strings.Join(texts, "\n\n")
		merged.Attachments = attachments
		merged.Source = editedSource(merged.Source)
		next := make([]protocol.QueuedMessage, 0, len(snap.QueuedMessages)-len(messageIDs)+1)
		next = append(next, snap.QueuedMessages[:first]...)
		next = append(next, merged)
		return append(next, snap.QueuedMessages[first+len(messageIDs):]...), nil
	})
}

// takeQueuedLocked takes the message that runs next off the queue, which must not be empty. Notices about other sessions that wait one behind the other come out as a single message, so several ends cost one turn; a message of any other kind keeps its own turn and its place. The caller holds la.mu.
func (la *liveSession) takeQueuedLocked() protocol.QueuedMessage {
	queue := la.snap.QueuedMessages
	n := slices.IndexFunc(queue, func(q protocol.QueuedMessage) bool {
		return q.Source == nil || q.Source.Kind != protocol.SessionMessageKindNotification
	})
	if n < 0 {
		n = len(queue)
	}
	n = max(n, 1)
	la.snap.QueuedMessages = queue[n:]
	if n == 1 {
		return queue[0]
	}
	return mergeNotices(queue[:n])
}

// noticeWeight orders the events of notices by how much they need a look.
var noticeWeight = map[string]int{
	protocol.SessionNotificationClosed:             1,
	protocol.SessionNotificationPermissionRequired: 2,
	protocol.SessionNotificationErrored:            3,
}

// mergeNotices joins the notices into one that is named by the event which needs a look most and the sessions it happened to.
func mergeNotices(notices []protocol.QueuedMessage) protocol.QueuedMessage {
	merged := notices[0]
	merged.Attachments = nil
	src := protocol.SessionMessageSource{Kind: protocol.SessionMessageKindNotification, Event: merged.Source.Event}
	for _, q := range notices {
		if noticeWeight[q.Source.Event] > noticeWeight[src.Event] {
			src.Event = q.Source.Event
		}
	}
	texts := make([]string, len(notices))
	var titles []string
	for i, q := range notices {
		texts[i] = shareOfReports(q.Text, len(notices))
		merged.Attachments = append(merged.Attachments, q.Attachments...)
		if q.Source.Event != src.Event {
			continue
		}
		src.SessionID = q.Source.SessionID
		if title := cmp.Or(q.Source.Title, q.Source.SessionID); !slices.Contains(titles, title) {
			titles = append(titles, title)
		}
	}
	src.Title = strings.Join(titles, ", ")
	merged.Text, merged.Source = strings.Join(texts, "\n\n"), &src
	return merged
}

// SendQueuedNow runs a waiting message at once on behalf of callerID, interrupting a running turn (see PromoteQueuedMessageNow).
func (m *Manager) SendQueuedNow(sessionID, callerID, messageID string) (protocol.SessionSnapshot, error) {
	snap, ok := m.Get(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	if _, err := checkQueued(snap, callerID, messageID); err != nil {
		return protocol.SessionSnapshot{}, err
	}
	out, err := m.PromoteQueuedMessageNow(sessionID, messageID)
	if err != nil {
		// The message left the queue between the check and the promotion.
		if cur, ok := m.Get(sessionID); ok && queueIndex(cur.QueuedMessages, messageID) < 0 {
			return protocol.SessionSnapshot{}, queueChanged(cur, callerID, fmt.Sprintf("queued message %q is no longer waiting (dispatched or withdrawn); re-read the queue", messageID))
		}
	}
	return out, err
}

// pendingFrom lists senderID's messages waiting in snap's queue, skipping exceptID.
func pendingFrom(snap protocol.SessionSnapshot, senderID, exceptID string) []QueueEntry {
	var out []QueueEntry
	for i, q := range snap.QueuedMessages {
		if q.ID != exceptID && q.Source != nil && q.Source.SessionID == senderID {
			out = append(out, queueEntry(q, i))
		}
	}
	return out
}
