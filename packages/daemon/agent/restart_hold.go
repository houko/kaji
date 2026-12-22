//go:build !js

package agent

import (
	"log"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Restart hold: while the daemon settles for an update restart (the server's daemon.prepare_restart), no new turn starts. A prompt that arrives meanwhile waits in its agent's queue, as it does behind a running turn, and a turn that ends leaves the rest of its queue waiting. The agents holding prompts are recorded in the store, so the end of the hold, or the daemon that comes up after the restart, starts them.

// HoldTurns switches the restart hold. Releasing it starts the first waiting prompt of every agent that held one.
func (m *Manager) HoldTurns(hold bool) {
	if hold {
		m.turnHold.Store(true)
		return
	}
	if m.turnHold.Swap(false) {
		m.ResumeHeldTurns()
	}
}

// TurnsHeld reports whether the restart hold is in effect.
func (m *Manager) TurnsHeld() bool { return m.turnHold.Load() }

// noteHeld records that agentID holds prompts for the end of the restart hold.
func (m *Manager) noteHeld(agentID string) {
	if err := m.store.AddRestartHeldAgent(agentID); err != nil {
		log.Printf("agent %s: record prompt held for restart: %v", agentID, err)
	}
}

// turnsHeldLocked reports whether la may not start a turn now: a restart hold is in effect, or the work its worker did while no daemon ran is still being applied. Caller holds la.mu.
func (m *Manager) turnsHeldLocked(la *liveAgent) bool { return m.turnHold.Load() || la.reattaching }

// noteHeldLocked records that la holds prompts for the end of what holds them. Caller holds la.mu.
func (m *Manager) noteHeldLocked(la *liveAgent) {
	if la.reattaching {
		la.reattachHeld = true
		return
	}
	m.noteHeld(la.snap.ID)
}

// ResumeHeldTurns starts the first waiting prompt, or the next goal turn, of every agent recorded as held by a restart hold. It does nothing while a hold is in effect. The daemon calls it at start for the prompts the previous daemon held for its restart.
func (m *Manager) ResumeHeldTurns() {
	if m.turnHold.Load() {
		return
	}
	ids, err := m.store.TakeRestartHeldAgents()
	if err != nil {
		log.Printf("agents: read prompts held for restart: %v", err)
		return
	}
	for _, id := range ids {
		m.resumeHeld(id)
	}
}

func (m *Manager) resumeHeld(agentID string) {
	la, ok := m.lookup(agentID)
	if !ok {
		return
	}
	la.mu.Lock()
	st := la.snap.Status
	if la.reattaching {
		// The end of the reattachment starts the prompts instead.
		la.reattachHeld = true
		la.mu.Unlock()
		return
	}
	if la.rewinding || st == protocol.AgentStatusRunning || st == protocol.AgentStatusInitializing || st == protocol.AgentStatusClosed {
		la.mu.Unlock()
		return
	}
	if len(la.snap.QueuedMessages) == 0 {
		la.mu.Unlock()
		// A held goal turn was dropped rather than queued; the goal continues if it is still active.
		m.continueGoal(agentID)
		return
	}
	next := la.snap.QueuedMessages[0]
	la.snap.QueuedMessages = la.snap.QueuedMessages[1:]
	if saved, err := m.store.SaveAgent(la.snap); err == nil {
		la.snap = saved
	}
	defer la.beginHandoverLocked()()
	la.mu.Unlock()
	// The queued prompt already holds its delivery receipt, so dispatch it directly, as the end of a turn does.
	if _, err := m.deliverMessage(protocol.SendAgentMessageRequest{
		AgentID:          agentID,
		Text:             next.Text,
		Attachments:      next.Attachments,
		TurnStallMinutes: next.TurnStallMinutes,
	}, next.ClientMessageID, next.Source); err != nil {
		log.Printf("agent %s: send prompt held for restart: %v", agentID, err)
	}
}
