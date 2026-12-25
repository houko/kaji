//go:build !js

package session

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AskParent records askerID's question for its parent and delivers it to the parent as a marked question. The asker is expected to end its turn; Reply (or the ask timeout) resumes it with a marked reply, so neither side polls.
func (m *Manager) AskParent(askerID, question string) (store.ParentQuestion, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return store.ParentQuestion{}, errors.New("question is required")
	}
	asker, ok := m.Get(askerID)
	if !ok {
		return store.ParentQuestion{}, fmt.Errorf("session %q not found", askerID)
	}
	if asker.ParentSessionID == "" {
		return store.ParentQuestion{}, errors.New("ask_parent needs a parent: this session was not created by another session")
	}
	parent, ok := m.Get(asker.ParentSessionID)
	if !ok || parent.Archived || parent.Status == protocol.SessionStatusClosed {
		return store.ParentQuestion{}, fmt.Errorf("parent session %q is no longer available", asker.ParentSessionID)
	}
	q := store.ParentQuestion{
		ID:              "aq-" + uuid.NewString()[:8],
		AskerSessionID:  asker.ID,
		ParentSessionID: parent.ID,
		Question:        question,
		CreatedAt:       time.Now().UTC(),
	}
	if wait := m.askTimeout(); wait > 0 {
		deadline := q.CreatedAt.Add(wait)
		q.Deadline = &deadline
	}
	if err := m.restoreParentQuestion(q); err != nil {
		return store.ParentQuestion{}, err
	}
	// The question reports the asker's current turn, so that turn's end needs no separate finish notice.
	m.markReported(asker, parent.ID)
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindQuestion, SessionID: asker.ID, Title: asker.Title}
	if _, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: parent.ID, Text: formatParentQuestion(asker, q)}, src); err != nil {
		m.takeParentQuestion(q.ID)
		return store.ParentQuestion{}, err
	}
	return q, nil
}

// Reply answers an open question and resumes the asker with the answer. callerID is the replying session ("" for an external client); a session may only answer questions asked to it. A session caller is told when the asker finishes the resumed work.
func (m *Manager) Reply(callerID, questionID, answer string) (protocol.SessionSnapshot, error) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return protocol.SessionSnapshot{}, errors.New("answer is required")
	}
	m.orch.mu.Lock()
	q, ok := m.orch.questions[questionID]
	m.orch.mu.Unlock()
	if ok && callerID != "" && callerID != q.ParentSessionID {
		return protocol.SessionSnapshot{}, fmt.Errorf("question %q was asked to session %s; only it can reply", questionID, q.ParentSessionID)
	}
	// Taking the question first makes concurrent replies answer it once.
	if q, ok = m.takeParentQuestion(questionID); !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("question %q is not open: it was already answered, timed out or its asker is gone", questionID)
	}
	if _, ok := m.Get(q.AskerSessionID); !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("asking session %q no longer exists", q.AskerSessionID)
	}
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindReply, SessionID: q.ParentSessionID}
	if parent, ok := m.Get(q.ParentSessionID); ok {
		src.Title = parent.Title
	}
	subID := ""
	if callerID != "" {
		subID = m.SubscribeFinish(callerID, q.AskerSessionID)
	}
	body := fmt.Sprintf("Your parent answered %s:\n\n%s", q.ID, answer)
	snap, err := m.sendMessage(protocol.SendSessionMessageRequest{SessionID: q.AskerSessionID, Text: body}, src)
	if err != nil {
		if subID != "" {
			m.dropSubscription(subID)
		}
		m.restoreParentQuestion(q)
		return protocol.SessionSnapshot{}, err
	}
	return snap, nil
}

// OpenParentQuestion returns the latest question askerID is waiting on, if any.
func (m *Manager) OpenParentQuestion(askerID string) (store.ParentQuestion, bool) {
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	var latest store.ParentQuestion
	found := false
	for _, q := range m.orch.questions {
		if q.AskerSessionID == askerID && (!found || q.CreatedAt.After(latest.CreatedAt)) {
			latest, found = q, true
		}
	}
	return latest, found
}

func (m *Manager) askTimeout() time.Duration {
	m.orch.mu.Lock()
	fn := m.orch.tools.AskTimeout
	m.orch.mu.Unlock()
	if fn == nil {
		return 0
	}
	return fn()
}

func formatParentQuestion(asker protocol.SessionSnapshot, q store.ParentQuestion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Session %s (%s) asks you:\n\n%s\n\n", asker.ID, asker.Title, q.Question)
	fmt.Fprintf(&b, "It has ended its turn and waits for your answer. Answer with `reply` {\"questionId\": %q, \"answer\": \"...\"}.", q.ID)
	if q.Deadline != nil {
		fmt.Fprintf(&b, " If you do not answer by %s, it continues on its own.", q.Deadline.Format(time.RFC3339))
	}
	return b.String()
}

func (m *Manager) loadParentQuestions() error {
	questions, err := m.store.ListParentQuestions()
	if err != nil {
		return err
	}
	for _, q := range questions {
		_, askerOK := m.Get(q.AskerSessionID)
		_, parentOK := m.Get(q.ParentSessionID)
		if !askerOK || !parentOK {
			if m.Gone(q.AskerSessionID) || m.Gone(q.ParentSessionID) {
				_ = m.store.DeleteParentQuestion(q.ID)
			}
			continue
		}
		m.orch.mu.Lock()
		m.orch.questions[q.ID] = q
		m.orch.mu.Unlock()
		m.armQuestionDeadline(q)
	}
	return nil
}

func (m *Manager) armQuestionDeadline(q store.ParentQuestion) {
	if q.Deadline == nil {
		return
	}
	wait := max(time.Until(*q.Deadline), 0)
	id := q.ID
	m.orch.mu.Lock()
	defer m.orch.mu.Unlock()
	if _, open := m.orch.questions[id]; !open {
		return
	}
	if t, ok := m.orch.questionTimers[id]; ok {
		t.Stop()
	}
	m.orch.questionTimers[id] = time.AfterFunc(wait, func() {
		m.releaseParentQuestion(id, protocol.SessionNotificationQuestionTimedOut, "Your parent did not answer question %s in time. Continue on your own judgment and state the assumption you made in your report.")
	})
}

// takeParentQuestion removes an open question and stops its deadline; ok is false when it was no longer open.
func (m *Manager) takeParentQuestion(id string) (store.ParentQuestion, bool) {
	m.orch.mu.Lock()
	q, ok := m.orch.questions[id]
	delete(m.orch.questions, id)
	if t, has := m.orch.questionTimers[id]; has {
		t.Stop()
		delete(m.orch.questionTimers, id)
	}
	m.orch.mu.Unlock()
	if ok {
		_ = m.store.DeleteParentQuestion(id)
	}
	return q, ok
}

// restoreParentQuestion opens (or reopens) a question: it is saved, tracked and its deadline armed.
func (m *Manager) restoreParentQuestion(q store.ParentQuestion) error {
	if err := m.store.SaveParentQuestion(q); err != nil {
		return err
	}
	m.orch.mu.Lock()
	m.orch.questions[q.ID] = q
	m.orch.mu.Unlock()
	m.armQuestionDeadline(q)
	return nil
}

// releaseParentQuestion ends an open question without an answer and tells the asker why; format takes the question ID.
func (m *Manager) releaseParentQuestion(id, event, format string) {
	q, ok := m.takeParentQuestion(id)
	if !ok {
		return
	}
	asker, ok := m.Get(q.AskerSessionID)
	if !ok || asker.Archived || asker.Status == protocol.SessionStatusClosed {
		return
	}
	src := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindReply, SessionID: q.ParentSessionID, Event: event}
	if parent, ok := m.Get(q.ParentSessionID); ok {
		src.Title = parent.Title
	}
	_, _ = m.sendMessage(protocol.SendSessionMessageRequest{SessionID: asker.ID, Text: fmt.Sprintf(format, q.ID)}, src)
}

// closeParentQuestions runs when sessionID is archived or deleted: its own questions are withdrawn, and children waiting on its answer are told to continue on their own.
func (m *Manager) closeParentQuestions(sessionID string) {
	m.orch.mu.Lock()
	var asked, owed []string
	for id, q := range m.orch.questions {
		switch sessionID {
		case q.AskerSessionID:
			asked = append(asked, id)
		case q.ParentSessionID:
			owed = append(owed, id)
		}
	}
	m.orch.mu.Unlock()
	for _, id := range asked {
		m.takeParentQuestion(id)
	}
	for _, id := range owed {
		m.releaseParentQuestion(id, protocol.SessionNotificationClosed, "Your parent was closed before it answered question %s. Continue on your own judgment and state the assumption you made in your report.")
	}
}
