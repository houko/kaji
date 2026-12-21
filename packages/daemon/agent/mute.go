//go:build !js

package agent

import (
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetMute mutes the agent's notifications until the request's end (indefinitely without one), or unmutes it. Muting keeps the agent's unread state and badges; only the notifications about it stop.
func (m *Manager) SetMute(req protocol.AgentMuteRequest) (protocol.AgentSnapshot, error) {
	until, err := protocol.MuteUntil(req.Muted, req.Until, time.Now())
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la, ok := m.lookup(req.AgentID)
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", req.AgentID)
	}
	la.mu.Lock()
	if la.deleted || la.snap.Archived {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q is archived", req.AgentID)
	}
	la.snap.Muted = req.Muted
	la.snap.MutedUntil = until
	saved, err := m.store.SaveAgent(la.snap)
	if err != nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return saved, nil
}

// ClearExpiredMute drops the agent's mute once its end has passed and reports whether the agent is still muted at now.
func (m *Manager) ClearExpiredMute(agentID string, now time.Time) bool {
	la, ok := m.lookup(agentID)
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
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err == nil {
		m.broadcastUpdate(saved)
	}
	return false
}

// TurnStartedAt is when the agent's latest turn started in this daemon, zero when none did since it started.
func (m *Manager) TurnStartedAt(agentID string) time.Time {
	la, ok := m.lookup(agentID)
	if !ok {
		return time.Time{}
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.turnStartedAt
}
