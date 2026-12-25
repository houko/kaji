//go:build !js

package agent

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// QueueEntry is one queued message as an orchestrating agent sees it.
type QueueEntry struct {
	ID            string    `json:"id"`
	Position      int       `json:"position"`
	Text          string    `json:"text"`
	SourceAgentID string    `json:"sourceAgentId,omitempty"`
	Attachments   int       `json:"attachments,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// QueueView is an agent's queue as one caller may see and edit it. The agent's parent and external clients see every message; another agent sees only the messages it sent, at their real positions.
type QueueView struct {
	AgentID  string               `json:"agentId"`
	Status   protocol.AgentStatus `json:"status"`
	Length   int                  `json:"length"`
	Messages []QueueEntry         `json:"messages"`
}

// QueueChangedError reports that a queue edit no longer matches the agent's queue: a message was dispatched, withdrawn or moved since the caller read it. Queue is the current queue so the caller can retry against it.
type QueueChangedError struct {
	Reason string
	Queue  QueueView
}

func (e *QueueChangedError) Error() string {
	return "QUEUE_CHANGED: " + e.Reason
}

// canEditQueued reports whether callerID may change one queued message of agent: external clients ("") and the agent's parent manage the whole queue; any other agent only the messages it sent.
func canEditQueued(agent protocol.AgentSnapshot, q protocol.QueuedMessage, callerID string) bool {
	return callerID == "" || agent.ParentAgentID == callerID || (q.Source != nil && q.Source.AgentID == callerID)
}

func queueEntry(q protocol.QueuedMessage, pos int) QueueEntry {
	e := QueueEntry{ID: q.ID, Position: pos, Text: q.Text, Attachments: len(q.Attachments), CreatedAt: q.CreatedAt}
	if q.Source != nil {
		e.SourceAgentID = q.Source.AgentID
	}
	return e
}

// ViewQueue returns snap's queue as callerID may see it.
func ViewQueue(snap protocol.AgentSnapshot, callerID string) QueueView {
	v := QueueView{AgentID: snap.ID, Status: snap.Status, Length: len(snap.QueuedMessages), Messages: []QueueEntry{}}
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

func queueChanged(snap protocol.AgentSnapshot, callerID, reason string) error {
	return &QueueChangedError{Reason: reason, Queue: ViewQueue(snap, callerID)}
}

// checkQueued finds messageID in snap's queue and checks that callerID may edit it.
func checkQueued(snap protocol.AgentSnapshot, callerID, messageID string) (int, error) {
	i := queueIndex(snap.QueuedMessages, messageID)
	if i < 0 {
		return -1, queueChanged(snap, callerID, fmt.Sprintf("queued message %q is no longer waiting (dispatched or withdrawn); re-read the queue", messageID))
	}
	if !canEditQueued(snap, snap.QueuedMessages[i], callerID) {
		return -1, fmt.Errorf("queued message %q was sent by someone else; only the agent's parent or the message's sender can change it", messageID)
	}
	return i, nil
}

// QueueFor returns agentID's queue as callerID may see it.
func (m *Manager) QueueFor(agentID, callerID string) (QueueView, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return QueueView{}, fmt.Errorf("agent %q not found", agentID)
	}
	return ViewQueue(snap, callerID), nil
}

// editQueue replaces agentID's queue with what fn returns, under the agent lock, then saves and broadcasts the agent. fn must build a new slice rather than modify the one it reads.
func (m *Manager) editQueue(agentID string, fn func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error)) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	saved, err := m.editQueueLocked(la, fn)
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// editQueueLocked is editQueue without the broadcast. Caller holds la.mu.
func (m *Manager) editQueueLocked(la *liveAgent, fn func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error)) (protocol.AgentSnapshot, error) {
	next, err := fn(la.snap)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	candidate := la.snap
	candidate.QueuedMessages = next
	saved, err := m.store.SaveAgent(candidate)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la.snap = saved
	return saved, nil
}

// withdrawQueued takes the message find names out of agentID's queue for good and tells its waiting sender (see WaitForQueuedMessage).
func (m *Manager) withdrawQueued(agentID, messageID string, find func(snap protocol.AgentSnapshot) (int, error)) (protocol.AgentSnapshot, error) {
	la, ok := m.lookup(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	saved, err := m.editQueueLocked(la, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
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
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// withdrawnLocked returns the channel that closes when the queued message is withdrawn. Caller holds la.mu.
func (la *liveAgent) withdrawnLocked(messageID string) chan struct{} {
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
func (m *Manager) UpdateQueuedMessage(agentID, callerID, messageID, text string) (protocol.AgentSnapshot, error) {
	if strings.TrimSpace(text) == "" {
		return protocol.AgentSnapshot{}, errors.New("text is required")
	}
	return m.editQueue(agentID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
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

// editedSource is the source of a waiting message whose text was edited: it says more than which turn ended, so the end of a wait for that turn must not withdraw it.
func editedSource(src *protocol.AgentMessageSource) *protocol.AgentMessageSource {
	if src == nil || src.TurnID == "" {
		return src
	}
	edited := *src
	edited.TurnID = ""
	return &edited
}

// WithdrawQueuedMessage removes a waiting message on behalf of callerID.
func (m *Manager) WithdrawQueuedMessage(agentID, callerID, messageID string) (protocol.AgentSnapshot, error) {
	return m.withdrawQueued(agentID, messageID, func(snap protocol.AgentSnapshot) (int, error) {
		return checkQueued(snap, callerID, messageID)
	})
}

// MoveQueuedMessage moves a waiting message to position (0 is next to run), clamped to the queue.
func (m *Manager) MoveQueuedMessage(agentID, callerID, messageID string, position int) (protocol.AgentSnapshot, error) {
	return m.editQueue(agentID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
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
func (m *Manager) MergeQueuedMessages(agentID, callerID string, messageIDs []string) (protocol.AgentSnapshot, error) {
	if len(messageIDs) < 2 {
		return protocol.AgentSnapshot{}, errors.New("merge needs at least two queued message IDs")
	}
	seen := make(map[string]bool, len(messageIDs))
	for _, id := range messageIDs {
		if seen[id] {
			return protocol.AgentSnapshot{}, fmt.Errorf("queued message %q is listed twice", id)
		}
		seen[id] = true
	}
	return m.editQueue(agentID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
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
		var attachments []protocol.AgentAttachment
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

// SendQueuedNow runs a waiting message at once on behalf of callerID, interrupting a running turn (see PromoteQueuedMessageNow).
func (m *Manager) SendQueuedNow(agentID, callerID, messageID string) (protocol.AgentSnapshot, error) {
	snap, ok := m.Get(agentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	if _, err := checkQueued(snap, callerID, messageID); err != nil {
		return protocol.AgentSnapshot{}, err
	}
	out, err := m.PromoteQueuedMessageNow(agentID, messageID)
	if err != nil {
		// The message left the queue between the check and the promotion.
		if cur, ok := m.Get(agentID); ok && queueIndex(cur.QueuedMessages, messageID) < 0 {
			return protocol.AgentSnapshot{}, queueChanged(cur, callerID, fmt.Sprintf("queued message %q is no longer waiting (dispatched or withdrawn); re-read the queue", messageID))
		}
	}
	return out, err
}

// pendingFrom lists senderID's messages waiting in snap's queue, skipping exceptID.
func pendingFrom(snap protocol.AgentSnapshot, senderID, exceptID string) []QueueEntry {
	var out []QueueEntry
	for i, q := range snap.QueuedMessages {
		if q.ID != exceptID && q.Source != nil && q.Source.AgentID == senderID {
			out = append(out, queueEntry(q, i))
		}
	}
	return out
}
