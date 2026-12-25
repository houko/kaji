//go:build !js

package agent

import (
	"reflect"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// waitCheckInterval is how often an agent that waits is looked at again. What it waits for normally wakes it with a message; this notices when that did not happen: the message could not be delivered, an agent was lost in a restart, a lock's queue was left.
const waitCheckInterval = 5 * time.Second

// turnWait is what an agent waits for as its turn ends.
type turnWait struct {
	on *protocol.AgentWaitingOn
	// over is set when all of it ended already: the message about it is on its way or was what the turn was about.
	over bool
}

// turnWaits returns what the agent waits for if its running turn ends now with turnErr. The caller does not hold la.mu.
func (m *Manager) turnWaits(la *liveAgent, turnErr error) turnWait {
	if turnErr != nil {
		return turnWait{}
	}
	la.mu.Lock()
	agentID := la.snap.ID
	la.mu.Unlock()
	return turnWait{on: m.waitsFor(agentID, false), over: m.waitsFor(agentID, true) == nil}
}

// waitsFor returns the other agents, the background subagents and the lock whose end wakes agentID, nil for none. While an agent it follows needs a permission or an answer there is nothing to wait for, as the user may have to give it. again asks about an agent that waits already: an agent it follows that no longer works then does not count, since the message about its end would have arrived, while a subagent it waited for still does for ownTurnGrace after its end, since the provider's own turn about it is due.
func (m *Manager) waitsFor(agentID string, again bool) *protocol.AgentWaitingOn {
	var w protocol.AgentWaitingOn
	for _, sub := range m.FinishSubscriptions(agentID) {
		if (sub.Remote != nil || sub.Queued != nil) && !sub.Done {
			w.AgentIDs = append(w.AgentIDs, sub.ChildAgentID)
			continue
		}
		child, ok := m.Get(sub.ChildAgentID)
		if sub.Done || !ok || child.Archived {
			continue
		}
		if protocol.AgentNeedsInput(child) {
			return nil
		}
		if again && !protocol.AgentWorking(child) && sub.FollowingSince == nil && len(child.QueuedMessages) == 0 && !m.waitsForLock(child.ID) {
			continue
		}
		w.AgentIDs = append(w.AgentIDs, child.ID)
	}
	slices.Sort(w.AgentIDs)
	if la, ok := m.lookup(agentID); ok {
		la.mu.Lock()
		turnDue := again && la.snap.WaitingOn != nil && la.snap.WaitingOn.Subagents > 0
		for _, s := range la.snap.ProviderSubagents {
			if s.Background && (!s.Status.Finished() || turnDue && time.Since(s.UpdatedAt) < m.orch.ownTurnGrace) {
				w.Subagents++
			}
		}
		la.mu.Unlock()
	}
	if name, waits := m.lockWait(agentID); waits {
		w.Lock = name
	}
	if len(w.AgentIDs) == 0 && w.Subagents == 0 && w.Lock == "" {
		return nil
	}
	return &w
}

// startWaitLocked notes what the agent waits for as its turn ends, nil for nothing. The caller holds la.mu.
func (m *Manager) startWaitLocked(la *liveAgent, w turnWait) {
	la.snap.WaitingOn = w.on
	if w.on != nil {
		m.checkWaitLaterLocked(la, w.over)
	}
}

// resumeWaits goes on checking the agents that waited when the daemon stopped.
func (m *Manager) resumeWaits() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, la := range m.agents {
		la.mu.Lock()
		if la.snap.WaitingOn != nil {
			m.checkWaitLaterLocked(la, false)
		}
		la.mu.Unlock()
	}
}

// checkWaitLaterLocked arms the next checkWait, soon when the wait looks over. The caller holds la.mu.
func (m *Manager) checkWaitLaterLocked(la *liveAgent, over bool) {
	if la.waitCheck != nil {
		la.waitCheck.Stop()
	}
	wait := m.orch.waitCheckInterval
	if over {
		wait /= 10
	}
	var t *time.Timer
	t = time.AfterFunc(wait, func() { m.checkWait(la, func() bool { return la.waitCheck == t }, over) })
	la.waitCheck = t
}

// checkWait brings what an agent waits for up to date and raises its finish once nothing is left that wakes it. over says that the last look found nothing either: a single one can fall between an agent's end and the message about it. current reports, under la.mu, whether no later check replaced this one.
func (m *Manager) checkWait(la *liveAgent, current func() bool, over bool) {
	la.mu.Lock()
	agentID := la.snap.ID
	la.mu.Unlock()
	waits := m.waitsFor(agentID, true)

	la.mu.Lock()
	if !current() || la.deleted || la.snap.WaitingOn == nil {
		la.mu.Unlock()
		return
	}
	// A message on its way starts the next turn.
	if waits == nil && (len(la.snap.QueuedMessages) > 0 || la.handover != nil) {
		waits = la.snap.WaitingOn
	}
	attention := ""
	switch {
	case waits == nil && over:
		la.snap.WaitingOn = nil
		attention = settleAttention(&la.snap, false, false, time.Now().UTC())
	default:
		m.checkWaitLaterLocked(la, waits == nil)
		if waits == nil || reflect.DeepEqual(waits, la.snap.WaitingOn) {
			la.mu.Unlock()
			return
		}
		la.snap.WaitingOn = waits
	}
	if saved, err := m.store.SaveAgent(la.snap); err == nil {
		la.snap = saved
	}
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
	if attention != "" {
		m.broadcastAttention(AttentionSignal{Agent: snap, Reason: attention, UnreadSince: snap.AttentionTimestamp})
	}
}
