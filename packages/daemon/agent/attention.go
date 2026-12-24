//go:build !js

package agent

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionSignal announces that an agent finished, failed or started waiting for permission. The daemon turns it into per-client notifications and pushes.
type AttentionSignal struct {
	Agent  protocol.AgentSnapshot
	Reason string // protocol.AttentionFinished | AttentionError | AttentionPermission
	// UnreadSince is the timestamp of the unread attention this signal belongs to, so repeated finishes of an unread agent notify once. Nil for permission prompts.
	UnreadSince *time.Time
	// Message replaces the notification body when set: what a silent scheduled run reports through schedule_notify, or why a schedule's pre-run gate failed.
	Message string
}

// raisesAttention reports whether the agent's attention is announced; sub-agents report to their parent instead of the user, as Paseo's delegated agents do.
func raisesAttention(s protocol.AgentSnapshot) bool {
	return s.ParentAgentID == "" && !s.Archived
}

func (m *Manager) broadcastAttention(sig AttentionSignal) {
	if !raisesAttention(sig.Agent) {
		return
	}
	m.mu.RLock()
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		if l.OnAttention != nil {
			ls = append(ls, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range ls {
		l.OnAttention(sig)
	}
}

// settleAttention updates the attention of an agent whose turn just ended and returns the signal to broadcast ("" for none). The caller holds la.mu and has already set the final status. A pending permission or question ends with the turn; an error raises error attention unless one is already unread; a finish raises finished attention, keeping the timestamp of a finish that is still unread. A turn that hands off to a queued message or ends to wait for other work (continues) raises nothing, as another turn follows. The finish of a silent scheduled run (LabelScheduleSilent) stays read unless the run already asked for the user through schedule_notify.
func settleAttention(snap *protocol.AgentSnapshot, failed, continues bool, now time.Time) string {
	if protocol.AttentionKind(snap.AttentionReason) == protocol.AttentionPermission {
		snap.AttentionRequired = false
		snap.AttentionReason = ""
		snap.AttentionTimestamp = nil
	}
	if continues {
		return ""
	}
	if failed {
		// An error outranks an unread finish, which would otherwise make the failure look green.
		if snap.AttentionRequired && snap.AttentionReason == protocol.AttentionError {
			return ""
		}
		snap.AttentionRequired = true
		snap.AttentionReason = protocol.AttentionError
		snap.AttentionTimestamp = &now
		return protocol.AttentionError
	}
	if snap.AttentionRequired {
		if snap.AttentionReason == protocol.AttentionFinished {
			return protocol.AttentionFinished
		}
		return ""
	}
	if snap.Labels[protocol.LabelScheduleSilent] != "" {
		return ""
	}
	snap.AttentionRequired = true
	snap.AttentionReason = protocol.AttentionFinished
	snap.AttentionTimestamp = &now
	return protocol.AttentionFinished
}

func (m *Manager) liveAgent(agentID string) (*liveAgent, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("agent %q not found", agentID)
	}
	return la, nil
}

// ClearAttention marks an agent's finish or error as read. Attention for a permission or question that is still pending stays, because the prompt still needs an answer; archived agents are left alone.
func (m *Manager) ClearAttention(agentID string) (protocol.AgentSnapshot, error) {
	la, err := m.liveAgent(agentID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la.mu.Lock()
	s := la.snap
	pending := len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0
	if s.Archived || !s.AttentionRequired || pending {
		la.mu.Unlock()
		return s, nil
	}
	la.snap.AttentionRequired = false
	la.snap.AttentionReason = ""
	la.snap.AttentionTimestamp = nil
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

// RaiseAttention marks the agent unread for reason and announces it, with message as the notification body (the agent's last reply when empty). A silent scheduled run uses it to ask for the user, and a failed schedule gate to reach a heartbeat's agent. A pending permission or question keeps its own attention reason.
func (m *Manager) RaiseAttention(agentID, reason, message string) (protocol.AgentSnapshot, error) {
	la, err := m.liveAgent(agentID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la.mu.Lock()
	if la.snap.Archived {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent is archived: %s", agentID)
	}
	if protocol.AttentionKind(la.snap.AttentionReason) != protocol.AttentionPermission {
		now := time.Now().UTC()
		la.snap.AttentionRequired = true
		la.snap.AttentionReason = reason
		la.snap.AttentionTimestamp = &now
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err != nil {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, err
	}
	la.snap = saved
	la.mu.Unlock()
	m.broadcastUpdate(saved)
	m.broadcastAttention(AttentionSignal{Agent: saved, Reason: reason, UnreadSince: saved.AttentionTimestamp, Message: message})
	return saved, nil
}

// EndSilentRun closes silent scheduled run runID on the agent: it drops the run's silent label and, when archive is set and the round stayed quiet and untouched, archives the agent. Quiet and untouched is checked under the agent's lock: the label still names runID (a message that arrived mid-run clears it), nothing raised attention, and the agent is settled with nothing pending or queued. It reports whether the agent was archived.
func (m *Manager) EndSilentRun(agentID, runID string, archive bool) (bool, error) {
	la, err := m.liveAgent(agentID)
	if err != nil {
		return false, err
	}
	la.mu.Lock()
	s := la.snap
	if s.Labels[protocol.LabelScheduleSilent] != runID {
		la.mu.Unlock()
		return false, nil
	}
	settled := s.Status == protocol.AgentStatusIdle || s.Status == protocol.AgentStatusClosed
	quiet := !s.Archived && !s.AttentionRequired && settled && len(s.PendingPermissions) == 0 && len(s.PendingQuestions) == 0 && len(s.QueuedMessages) == 0
	la.snap.Labels = mergeLabels(s.Labels, map[string]string{protocol.LabelScheduleSilent: ""})
	archived := archive && quiet
	if archived {
		la.snap.Archived = true
		la.snap.WaitingOn = nil
	}
	saved, err := m.store.SaveAgent(la.snap)
	if err != nil {
		la.mu.Unlock()
		return false, err
	}
	la.snap = saved
	la.mu.Unlock()
	if archived {
		m.afterArchiveChange(saved)
	} else {
		m.broadcastUpdate(saved)
	}
	return archived, nil
}

// unreadAttentionReason is the attention a read agent gets back when marked unread; "" while it is still working.
func unreadAttentionReason(status protocol.AgentStatus) string {
	switch status {
	case protocol.AgentStatusIdle, protocol.AgentStatusClosed:
		return protocol.AttentionFinished
	case protocol.AgentStatusError:
		return protocol.AttentionError
	}
	return ""
}

// MarkUnread restores finished (or error) attention on a settled agent the user has read.
func (m *Manager) MarkUnread(agentID string) (protocol.AgentSnapshot, error) {
	la, err := m.liveAgent(agentID)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	la.mu.Lock()
	s := la.snap
	reason := unreadAttentionReason(s.Status)
	if reason == "" || s.Archived || s.AttentionRequired || len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0 {
		la.mu.Unlock()
		return protocol.AgentSnapshot{}, fmt.Errorf("agent is no longer settled and read: %s", agentID)
	}
	now := time.Now().UTC()
	la.snap.AttentionRequired = true
	la.snap.AttentionReason = reason
	la.snap.AttentionTimestamp = &now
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

// ClearWorkspaceAttention marks every unread finish and error of the workspace's agents as read and returns the IDs it cleared. Pending permissions and questions are kept.
func (m *Manager) ClearWorkspaceAttention(workspaceID string) []string {
	var cleared []string
	for _, a := range m.List(workspaceID, false) {
		if !a.AttentionRequired || len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
			continue
		}
		if protocol.AttentionKind(a.AttentionReason) == protocol.AttentionPermission {
			continue
		}
		if _, err := m.ClearAttention(a.ID); err == nil {
			cleared = append(cleared, a.ID)
		}
	}
	sort.Strings(cleared)
	return cleared
}

// MarkWorkspaceUnread marks the workspace's most recently updated settled, read root agent as unread and returns its ID.
func (m *Manager) MarkWorkspaceUnread(workspaceID string) (string, error) {
	var candidates []protocol.AgentSnapshot
	for _, a := range m.List(workspaceID, false) {
		if a.ParentAgentID != "" || a.AttentionRequired || unreadAttentionReason(a.Status) == "" {
			continue
		}
		if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
			continue
		}
		candidates = append(candidates, a)
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("workspace has no read agent to mark unread: %s", workspaceID)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].UpdatedAt.Equal(candidates[j].UpdatedAt) {
			return candidates[i].UpdatedAt.After(candidates[j].UpdatedAt)
		}
		return candidates[i].ID < candidates[j].ID
	})
	snap, err := m.MarkUnread(candidates[0].ID)
	if err != nil {
		return "", err
	}
	return snap.ID, nil
}

// LastAssistantMessage returns the agent's latest assistant reply, joining the consecutive chunks a provider may stream it in.
func (m *Manager) LastAssistantMessage(agentID string) (string, error) {
	if _, ok := m.Get(agentID); !ok {
		return "", errors.New("agent not found")
	}
	// The store reports the highest sequence with every page; an empty page past the end reads just that.
	_, _, maxSeq, err := m.store.FetchTimeline(agentID, math.MaxInt64, 1, false)
	if err != nil {
		return "", err
	}
	after := maxSeq - 300
	if after < 0 {
		after = 0
	}
	var rows []protocol.TimelineRow
	for {
		page, hasMore, _, err := m.store.FetchTimeline(agentID, after, 1000, false)
		if err != nil {
			return "", err
		}
		rows = append(rows, page...)
		if !hasMore || len(page) == 0 {
			break
		}
		after = page[len(page)-1].Sequence
	}
	var chunks []string
	for i := len(rows) - 1; i >= 0; i-- {
		item := rows[i].Item
		if item.Type != protocol.TimelineAssistantMessage {
			if len(chunks) > 0 {
				break
			}
			continue
		}
		chunks = append(chunks, item.Text)
	}
	for i, j := 0, len(chunks)-1; i < j; i, j = i+1, j-1 {
		chunks[i], chunks[j] = chunks[j], chunks[i]
	}
	return strings.Join(chunks, ""), nil
}
