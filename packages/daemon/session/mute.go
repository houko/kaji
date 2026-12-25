//go:build !js

package session

import (
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetMute mutes the session's notifications until the request's end (indefinitely without one), or unmutes it. Muting keeps the session's unread state and badges; only the notifications about it stop.
func (m *Manager) SetMute(req protocol.SessionMuteRequest) (protocol.SessionSnapshot, error) {
	until, err := protocol.MuteUntil(req.Muted, req.Until, time.Now())
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	la, ok := m.lookup(req.SessionID)
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", req.SessionID)
	}
	la.mu.Lock()
	if la.deleted || la.snap.Archived {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q is archived", req.SessionID)
	}
	la.snap.Muted = req.Muted
	la.snap.MutedUntil = until
	saved, err := m.store.SaveSession(la.snap)
	if err != nil {
		la.mu.Unlock()
		return protocol.SessionSnapshot{}, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return saved, nil
}

// ClearExpiredMute drops the session's mute once its end has passed and reports whether the session is still muted at now.
func (m *Manager) ClearExpiredMute(sessionID string, now time.Time) bool {
	la, ok := m.lookup(sessionID)
	if !ok {
		return false
	}
	la.mu.Lock()
	if !la.snap.MuteExpired(now) || la.deleted {
		muted := la.snap.IsMuted(now)
		la.mu.Unlock()
		return muted
	}
	la.snap.Muted = false
	la.snap.MutedUntil = nil
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err == nil {
		m.broadcastUpdate(saved)
	}
	return false
}

// TurnStartedAt is when the session's latest turn started in this daemon, zero when none did since it started.
func (m *Manager) TurnStartedAt(sessionID string) time.Time {
	la, ok := m.lookup(sessionID)
	if !ok {
		return time.Time{}
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.turnStartedAt
}
