//go:build !js

package session

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// NeededSessions are the sessions other work still depends on although they may be done themselves: one that is told when another ends, one whose end another is told about, and one that was asked a question by its child. The lead of a swarm and its workers are among them.
func (m *Manager) NeededSessions() (map[string]bool, error) {
	questions, err := m.store.ListParentQuestions()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, q := range questions {
		out[q.AskerSessionID], out[q.ParentSessionID] = true, true
	}
	m.orch.mu.RLock()
	defer m.orch.mu.RUnlock()
	for _, sub := range m.orch.subs {
		if !sub.Done {
			out[sub.CallerSessionID], out[sub.ChildSessionID] = true, true
		}
	}
	return out, nil
}

// ArchiveFinished archives a session that has been finished since at and reports whether it did. A session that got something to do since then stays.
func (m *Manager) ArchiveFinished(sessionID string, at time.Time) (bool, error) {
	saved, ok, err := m.updateFinished(sessionID, at, func(a *protocol.SessionSnapshot) bool {
		if len(a.BackgroundWork) > 0 {
			return false
		}
		a.Archived = true
		a.Finish = &protocol.SessionFinish{At: at, AutoArchived: true}
		return true
	})
	if ok {
		m.afterArchiveChange(saved)
	}
	return ok, err
}

// KeepFinished notes why a session that has been finished since at is not archived; nil when nothing keeps it.
func (m *Manager) KeepFinished(sessionID string, at time.Time, kept *protocol.SessionKept) error {
	saved, ok, err := m.updateFinished(sessionID, at, func(a *protocol.SessionSnapshot) bool {
		old := a.Finish.Kept
		if old == kept || old != nil && kept != nil && *old == *kept {
			return false
		}
		a.Finish = &protocol.SessionFinish{At: at, Kept: kept}
		return true
	})
	if ok {
		m.broadcastUpdate(saved)
	}
	return err
}

// updateFinished changes and saves a session under its lock if it still is finished since at and change says so. A snapshot handed out before shares Finish, so change replaces it.
func (m *Manager) updateFinished(sessionID string, at time.Time, change func(*protocol.SessionSnapshot) bool) (protocol.SessionSnapshot, bool, error) {
	la, ok := m.lookup(sessionID)
	if !ok {
		return protocol.SessionSnapshot{}, false, nil
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	a := la.snap
	if la.deleted || la.rewinding || a.Archived || a.Finish == nil || !a.Finish.At.Equal(at) || !change(&a) {
		return a, false, nil
	}
	saved, err := m.store.SaveFinishedSession(a)
	if err != nil {
		return a, false, err
	}
	la.snap = saved
	return saved, true, nil
}
