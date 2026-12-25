//go:build !js

package agent

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Moving an agent to another host (T3 Code ThreadHandoff.ts, Cindy task migration): the source agent must be idle with nothing pending, takes no prompts while the destination imports it, and once moved stays read-only with a link to the agent that continues it. The destination creates that agent with the same provider and model in an approval-asking mode, copies the conversation and seeds its first turn with a context handoff; no turn starts on its own.

var (
	// ErrAgentMoved refuses prompts to an agent that continues on another host.
	ErrAgentMoved = errors.New("this agent moved to another host; continue it there")
	// errAgentMoving refuses prompts while another host imports the agent.
	errAgentMoving = errors.New("this agent is moving to another host")
)

// movePromptErrLocked reports why la cannot take a prompt because of a move, or nil. The caller holds la.mu.
func movePromptErrLocked(la *liveAgent) error {
	if la.moving {
		return errAgentMoving
	}
	if _, _, _, moved := protocol.AgentMovedTo(la.snap); moved {
		return ErrAgentMoved
	}
	return nil
}

// MoveBlocker returns the agent and why it cannot move now, or a nil blocker when it is idle with no turn, prompt, approval or question pending and was not moved already.
func (m *Manager) MoveBlocker(agentID string) (protocol.AgentSnapshot, *protocol.AgentMoveBlocker, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, nil, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.snap, moveBlockerLocked(la), nil
}

func moveBlockerLocked(la *liveAgent) *protocol.AgentMoveBlocker {
	s := la.snap
	if _, _, host, moved := protocol.AgentMovedTo(s); moved {
		return &protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockMoved, Detail: host}
	}
	busy := la.moving || la.rewinding || la.cancelTurn != nil ||
		s.Status == protocol.AgentStatusRunning || s.Status == protocol.AgentStatusInitializing ||
		len(s.QueuedMessages) > 0 || len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0
	if busy {
		return &protocol.AgentMoveBlocker{Code: protocol.AgentMoveBlockBusy, Detail: string(s.Status)}
	}
	return nil
}

// BeginMove holds prompts off the agent while the destination imports it. It fails when the agent stopped being movable or changed since its snapshot was packed at lastSeq, which is how a message sent during the transfer cancels the move.
func (m *Manager) BeginMove(agentID string, lastSeq int64) error {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if b := moveBlockerLocked(la); b != nil || la.snap.LastSequence != lastSeq {
		return errors.New("the agent changed while it was being sent; the move was canceled")
	}
	la.moving = true
	return nil
}

// EndMove lets the agent take prompts again. With a destination link (a moved, not copied, agent) it first marks the agent read-only with LabelMovedTo; a copy or failed move leaves it as it was.
func (m *Manager) EndMove(agentID, movedTo, hostName string) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	la.moving = false
	if movedTo == "" {
		snap := la.snap
		la.mu.Unlock()
		return snap, nil
	}
	// Snapshots handed out earlier share the Labels map and may be encoded concurrently, so change a copy.
	labels := maps.Clone(la.snap.Labels)
	if labels == nil {
		labels = make(map[string]string)
	}
	labels[protocol.LabelMovedTo] = movedTo
	labels[protocol.LabelMovedToHost] = hostName
	la.snap.Labels = labels
	la.snap.MoveProposal = nil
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

// MoveTimeline returns the items of the agent's active timeline as a move carries them. Checkpoint refs name snapshots that exist only in the source repository, so they are dropped; the per-turn diff stats stay.
func (m *Manager) MoveTimeline(agentID string) ([]protocol.TimelineItem, error) {
	rows, err := m.activeTimeline(agentID)
	if err != nil {
		return nil, err
	}
	items := make([]protocol.TimelineItem, 0, len(rows))
	for _, r := range rows {
		it := r.Item
		it.CheckpointRef, it.EndCheckpointRef = "", ""
		it.Streaming = false
		items = append(items, it)
	}
	return items, nil
}

// MovedAgent is an agent arriving from another host.
type MovedAgent struct {
	// AgentID is the new agent's ID, derived from the copy ID so a repeated import cannot create a second agent.
	AgentID        string
	WorkspaceID    string
	Cwd            string
	Source         protocol.AgentSnapshot
	SourceServerID string
	SourceHostName string
	Items          []protocol.TimelineItem
}

// ImportMoved creates the agent that continues a conversation moved from another host: the source's provider, model, thinking option and title, a mode no more permissive than approval-asking default, the copied timeline, and a context handoff for its first turn. No turn starts.
func (m *Manager) ImportMoved(in MovedAgent) (protocol.AgentSnapshot, error) {
	src := in.Source
	created, err := m.create(protocol.CreateAgentRequest{
		AgentID:     in.AgentID,
		WorkspaceID: in.WorkspaceID,
		Cwd:         in.Cwd,
		Config: protocol.AgentConfig{
			Provider:       src.Provider,
			Model:          src.Model,
			Mode:           protocol.ClampAgentMode(src.Mode, protocol.AgentModeDefault),
			ThinkingOption: src.ThinkingOption,
			Title:          src.Title,
			TitleSource:    src.TitleSource,
			Labels:         map[string]string{protocol.LabelContinuedFrom: protocol.AgentMoveLink(in.SourceServerID, src.ID)},
		},
	}, "")
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	var copied []protocol.TimelineRow
	for _, it := range in.Items {
		row, err := m.store.AppendTimelineRow(created.ID, created.Epoch, it)
		if err != nil {
			return created, err
		}
		copied = append(copied, row)
	}

	budget := m.handoffBudgetTokens(created.Provider, created.Model)
	header := chatHistoryHeader(chatHistoryContinued, src.Title, src.Cwd)
	if host := trimMetadata(in.SourceHostName); host != "" {
		header += "\nSource host: " + host
	}
	handoff := BuildContextHandoff(copied, ContextHandoffOptions{AgentID: created.ID, BudgetTokens: budget, Mode: HandoffFull, Header: header})
	m.mu.RLock()
	la := m.agents[created.ID]
	m.mu.RUnlock()
	la.mu.Lock()
	if len(copied) > 0 {
		la.snap.LastSequence = copied[len(copied)-1].Sequence
	}
	la.snap.LastUserText, la.snap.LastAssistantText = src.LastUserText, src.LastAssistantText
	m.setPendingHandoffLocked(la, handoff)
	saved, err := m.store.SaveAgent(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return created, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// ProposeMove records a move the agent asked for, shown as a confirmation card until the user starts or dismisses it.
func (m *Manager) ProposeMove(agentID string, p protocol.AgentMoveProposal) (protocol.AgentSnapshot, error) {
	if p.Mode != protocol.AgentMoveModeMove && p.Mode != protocol.AgentMoveModeCopy {
		return protocol.AgentSnapshot{}, fmt.Errorf("unknown move mode %q (want move or copy)", p.Mode)
	}
	p.Reason = strings.TrimSpace(p.Reason)
	p.RequestedAt = time.Now().UTC()
	return m.setMoveProposal(agentID, &p)
}

// DismissMoveProposal withdraws the move the agent proposed.
func (m *Manager) DismissMoveProposal(agentID string) (protocol.AgentSnapshot, error) {
	return m.setMoveProposal(agentID, nil)
}

func (m *Manager) setMoveProposal(agentID string, p *protocol.AgentMoveProposal) (protocol.AgentSnapshot, error) {
	m.mu.RLock()
	la, ok := m.agents[agentID]
	m.mu.RUnlock()
	if !ok {
		return protocol.AgentSnapshot{}, fmt.Errorf("agent %q not found", agentID)
	}
	la.mu.Lock()
	if p != nil {
		if _, _, _, moved := protocol.AgentMovedTo(la.snap); moved {
			la.mu.Unlock()
			return protocol.AgentSnapshot{}, ErrAgentMoved
		}
	}
	la.snap.MoveProposal = p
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
