//go:build !js

package session

import (
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReportProgress takes over what a session says about its progress.
func (m *Manager) ReportProgress(req protocol.SessionProgressReport) (protocol.SessionSnapshot, error) {
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	if la.deleted || la.snap.Archived || la.snap.Status == protocol.SessionStatusClosed {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is archived or closed", req.SessionID)
	}
	red := m.redactorFor(la.snap.WorkspaceID)
	req.Activity = red.Redact(req.Activity)
	if req.Needs != nil {
		needs := make([]protocol.SessionNeed, len(req.Needs))
		for i, n := range req.Needs {
			n.Text = red.Redact(n.Text)
			needs[i] = n
		}
		req.Needs = needs
	}
	if req.Tests != nil {
		tests := *req.Tests
		tests.Summary = red.Redact(tests.Summary)
		req.Tests = &tests
	}
	next, err := la.snap.Progress.Apply(req, time.Now().UTC())
	if err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	changed := la.snap
	changed.Progress = next
	saved, err := m.store.SaveSession(changed)
	if err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return saved, nil
}

// noteTodos follows the to-do list of turn turnID. Like setActivity it does not save the session; the end of the turn does.
func (m *Manager) noteTodos(la *liveSession, turnID string, todos []protocol.TodoItem) {
	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != turnID {
		la.mu.Unlock()
		return
	}
	next, changed := la.snap.Progress.WithTodos(todos, time.Now().UTC())
	if !changed {
		la.mu.Unlock()
		return
	}
	la.snap.Progress = next
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}

// resumeProgressLocked brings the progress in line with a message that starts or reaches a turn. The caller holds la.mu and saves the session. A turn that only goes on with the same work, such as a goal's, changes nothing.
func (la *liveSession) resumeProgressLocked(src *protocol.SessionMessageSource, text string) {
	answered := false
	if src == nil {
		// The digests of a watched pull request look like a user's message.
		answered = !prwatch.IsDigest(text)
	} else {
		switch src.Kind {
		case protocol.SessionMessageKindMessage, protocol.SessionMessageKindReply:
			answered = true
		case protocol.SessionMessageKindGoal, protocol.SessionMessageKindUsageResume, protocol.SessionMessageKindModelBackup, protocol.SessionMessageKindCompactRetry, protocol.SessionMessageKindCompaction:
			return
		}
	}
	la.snap.Progress = la.snap.Progress.Resumed(answered)
}
