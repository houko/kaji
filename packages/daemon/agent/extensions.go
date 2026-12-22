//go:build !js

package agent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListSubagents returns all non-archived child agents spawned under parentAgentID, leaving out the user's side chats beside it.
func (m *Manager) ListSubagents(parentAgentID string) []protocol.AgentSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.AgentSnapshot
	for _, la := range m.agents {
		la.mu.Lock()
		s := la.snap
		la.mu.Unlock()
		if s.ParentAgentID == parentAgentID && !s.Archived && s.SideChatOf == "" {
			out = append(out, s)
		}
	}
	return out
}

// RemoveQueuedMessage withdraws a pending follow-up prompt from an agent's queue.
func (m *Manager) RemoveQueuedMessage(agentID, messageID string) (protocol.AgentSnapshot, error) {
	return m.editQueue(agentID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
		i := queueIndex(snap.QueuedMessages, messageID)
		if i < 0 {
			return nil, fmt.Errorf("queued message %q not found", messageID)
		}
		next := make([]protocol.QueuedMessage, 0, len(snap.QueuedMessages)-1)
		next = append(next, snap.QueuedMessages[:i]...)
		return append(next, snap.QueuedMessages[i+1:]...), nil
	})
}

func (m *Manager) ReorderQueuedMessages(agentID string, messageIDs []string) (protocol.AgentSnapshot, error) {
	return m.ReorderQueue(protocol.QueueReorderRequest{AgentID: agentID, MessageIDs: messageIDs})
}

// ReorderQueue checks the caller's view and applies the order under the same lock as dispatch.
func (m *Manager) ReorderQueue(req protocol.QueueReorderRequest) (protocol.AgentSnapshot, error) {
	return m.editQueue(req.AgentID, func(snap protocol.AgentSnapshot) ([]protocol.QueuedMessage, error) {
		q := snap.QueuedMessages
		if req.ExpectedIDs != nil {
			if len(req.ExpectedIDs) != len(q) {
				return nil, queueChanged(snap, "", "the queue length changed")
			}
			for i, msg := range q {
				if req.ExpectedIDs[i] != msg.ID {
					return nil, queueChanged(snap, "", "the queue order changed")
				}
			}
		}
		byID := make(map[string]protocol.QueuedMessage, len(q))
		for _, msg := range q {
			byID[msg.ID] = msg
		}
		next := make([]protocol.QueuedMessage, 0, len(q))
		for _, id := range req.MessageIDs {
			if msg, ok := byID[id]; ok {
				next = append(next, msg)
				delete(byID, id)
			}
		}
		for _, msg := range q {
			if _, ok := byID[msg.ID]; ok {
				next = append(next, msg)
			}
		}
		return next, nil
	})
}

// PromoteQueuedMessageNow removes a queued message, aborts any active turn, and sends it immediately.
func (m *Manager) PromoteQueuedMessageNow(agentID, messageID string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	limitCfg := m.limitConfig()
	la.mu.Lock()
	if la.cancelTurn == nil {
		if la.limitHoldLocked(limitCfg) != nil {
			// The message keeps its place in the queue; it runs once the limit is raised or continued past.
			la.mu.Unlock()
			return protocol.AgentSnapshot{}, errors.New("the agent reached its cost cap or budget; raise the limit or continue once to send queued messages")
		}
	}
	var target *protocol.QueuedMessage
	next := make([]protocol.QueuedMessage, 0, len(la.snap.QueuedMessages))
	for _, q := range la.snap.QueuedMessages {
		if q.ID == messageID && target == nil {
			cp := q
			target = &cp
			continue
		}
		next = append(next, q)
	}
	if target == nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("queued message %q not found", messageID)
	}
	// Put promoted message at the front so aborting the current turn dispatches it next if running.
	cancel := la.cancelTurn
	if cancel != nil {
		la.snap.QueuedMessages = append([]protocol.QueuedMessage{*target}, next...)
		la.dispatchAfterCancel = true
		saved, _ := m.store.SaveAgent(la.snap)
		la.snap = saved
		la.mu.Unlock()
		m.broadcastUpdate(saved)
		cancel()
		return saved, nil
	}
	la.snap.QueuedMessages = next
	saved, _ := m.store.SaveAgent(la.snap)
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	return m.deliverPrompt(protocol.SendAgentMessageRequest{
		AgentID:          agentID,
		Text:             target.Text,
		Attachments:      target.Attachments,
		TurnStallMinutes: target.TurnStallMinutes,
	}, target.ClientMessageID, target.Source, true)
}

// CaptureRunningForRestart tags active running agents so they can be resumed on next daemon startup.
func (m *Manager) CaptureRunningForRestart() int {
	m.mu.RLock()
	agents := make([]*liveAgent, 0, len(m.agents))
	for _, la := range m.agents {
		agents = append(agents, la)
	}
	m.mu.RUnlock()

	count := 0
	for _, la := range agents {
		la.mu.Lock()
		// Studio owns its task checkpoints. A generic continuation would race the project coordinator.
		if !la.snap.Archived && la.snap.Labels["kaji.bot_role"] != "studio" && (la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing) {
			if la.snap.Labels == nil {
				la.snap.Labels = make(map[string]string)
			}
			la.snap.Labels[resumeOnStartupLabel] = "true"
			if saved, err := m.store.SaveAgent(la.snap); err == nil {
				la.snap = saved
			}
			count++
		}
		la.mu.Unlock()
	}
	return count
}

// ResumeRecoveredAgents dispatches a continuation prompt to any agents marked during shutdown.
func (m *Manager) ResumeRecoveredAgents(resumePrompt string) int {
	if strings.TrimSpace(resumePrompt) == "" {
		resumePrompt = "Daemon restarted while your turn was in progress. Review workspace state and continue cleanly."
	}
	m.mu.RLock()
	var ids []string
	for id, la := range m.agents {
		la.mu.Lock()
		if !la.snap.Archived && la.snap.Labels != nil && la.snap.Labels[resumeOnStartupLabel] == "true" {
			delete(la.snap.Labels, resumeOnStartupLabel)
			if saved, err := m.store.SaveAgent(la.snap); err == nil {
				la.snap = saved
			}
			if la.snap.Labels["kaji.bot_role"] != "studio" {
				ids = append(ids, id)
			}
		}
		la.mu.Unlock()
	}
	m.mu.RUnlock()

	for _, id := range ids {
		_, _ = m.SendMessage(protocol.SendAgentMessageRequest{
			AgentID: id,
			Text:    resumePrompt,
		})
	}
	return len(ids)
}
