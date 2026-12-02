//go:build !js

package agent

import (
	"fmt"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

const (
	handoffTailLimit = 80
	handoffMaxChars  = 16000
)

// SearchTimeline searches active timeline rows across all agents (or within a workspace).
func (m *Manager) SearchTimeline(req protocol.SearchAgentsRequest) (protocol.SearchAgentsResponse, error) {
	matches, err := m.store.SearchTimeline(req.Query, req.WorkspaceID, req.Limit)
	if err != nil {
		return protocol.SearchAgentsResponse{}, err
	}
	return protocol.SearchAgentsResponse{
		Query:   req.Query,
		Matches: matches,
	}, nil
}

// ListSubagents returns all non-archived child agents spawned under parentAgentID.
func (m *Manager) ListSubagents(parentAgentID string) []protocol.AgentSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.AgentSnapshot
	for _, la := range m.agents {
		la.mu.Lock()
		s := la.snap
		la.mu.Unlock()
		if s.ParentAgentID == parentAgentID && !s.Archived {
			out = append(out, s)
		}
	}
	return out
}

// RemoveQueuedMessage withdraws a pending follow-up prompt from an agent's queue.
func (m *Manager) RemoveQueuedMessage(agentID, messageID string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	next := make([]protocol.QueuedMessage, 0, len(la.snap.QueuedMessages))
	found := false
	for _, q := range la.snap.QueuedMessages {
		if q.ID == messageID {
			found = true
			continue
		}
		next = append(next, q)
	}
	if !found {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("queued message %q not found", messageID)
	}
	la.snap.QueuedMessages = next
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// ReorderQueuedMessages reorders pending queued prompts according to messageIDs.
func (m *Manager) ReorderQueuedMessages(agentID string, messageIDs []string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	byID := make(map[string]protocol.QueuedMessage, len(la.snap.QueuedMessages))
	for _, q := range la.snap.QueuedMessages {
		byID[q.ID] = q
	}
	reordered := make([]protocol.QueuedMessage, 0, len(la.snap.QueuedMessages))
	used := make(map[string]bool)
	for _, id := range messageIDs {
		if q, ok := byID[id]; ok && !used[id] {
			reordered = append(reordered, q)
			used[id] = true
		}
	}
	for _, q := range la.snap.QueuedMessages {
		if !used[q.ID] {
			reordered = append(reordered, q)
		}
	}
	la.snap.QueuedMessages = reordered
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// PromoteQueuedMessageNow removes a queued message, aborts any active turn, and sends it immediately.
func (m *Manager) PromoteQueuedMessageNow(agentID, messageID string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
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
	return m.deliverMessage(protocol.SendAgentMessageRequest{
		AgentID:     agentID,
		Text:        target.Text,
		Attachments: target.Attachments,
	}, target.ClientMessageID, target.Source)
}

// buildProviderSwitchHandoff formats recent conversation turns as a compact context block
// so a newly switched provider can seamlessly continue the session.
func (m *Manager) buildProviderSwitchHandoff(agentID string) string {
	rows, _, _, err := m.store.FetchTimeline(agentID, 0, 500, false)
	if err != nil || len(rows) == 0 {
		return ""
	}
	if len(rows) > handoffTailLimit {
		rows = rows[len(rows)-handoffTailLimit:]
	}
	var parts []string
	total := 0
	for _, r := range rows {
		var line string
		switch r.Item.Type {
		case protocol.TimelineUserMessage:
			line = "User: " + strings.TrimSpace(r.Item.Text)
		case protocol.TimelineAssistantMessage:
			line = "Assistant: " + strings.TrimSpace(r.Item.Text)
		case protocol.TimelineToolCall:
			summary := r.Item.ToolName
			if r.Item.Detail != nil {
				if r.Item.Detail.Command != "" {
					summary += " (" + r.Item.Detail.Command + ")"
				} else if r.Item.Detail.FilePath != "" {
					summary += " (" + r.Item.Detail.FilePath + ")"
				}
			}
			line = "Tool [" + string(r.Item.ToolStatus) + "]: " + summary
		default:
			continue
		}
		if len(line) > 1200 {
			line = line[:1200] + "…"
		}
		if total+len(line) > handoffMaxChars {
			break
		}
		parts = append(parts, line)
		total += len(line)
	}
	if len(parts) == 0 {
		return ""
	}
	return "<chat-history-summary>\n" + strings.Join(parts, "\n\n") + "\n</chat-history-summary>\n\n"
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
		if !la.snap.Archived && (la.snap.Status == protocol.AgentStatusRunning || la.snap.Status == protocol.AgentStatusInitializing) {
			if la.snap.Labels == nil {
				la.snap.Labels = make(map[string]string)
			}
			la.snap.Labels["resume_on_startup"] = "true"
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
		if !la.snap.Archived && la.snap.Labels != nil && la.snap.Labels["resume_on_startup"] == "true" {
			delete(la.snap.Labels, "resume_on_startup")
			if saved, err := m.store.SaveAgent(la.snap); err == nil {
				la.snap = saved
			}
			ids = append(ids, id)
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
