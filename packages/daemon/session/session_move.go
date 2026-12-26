//go:build !js

package session

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Moving a session to another host (T3 Code ThreadHandoff.ts, Cindy task migration): the source session must be idle with nothing pending, takes no prompts while the destination imports it, and once moved stays read-only with a link to the session that continues it. The destination creates that session with the same provider and model in an approval-asking mode, copies the conversation and seeds its first turn with a context handoff; no turn starts on its own.

var (
	// ErrSessionMoved refuses prompts to a session that continues on another host.
	ErrSessionMoved = errors.New("this session moved to another host; continue it there")
	// errSessionMoving refuses prompts while another host imports the session.
	errSessionMoving = errors.New("this session is moving to another host")
)

// movePromptErrLocked reports why la cannot take a prompt because of a move, or nil. The caller holds la.mu.
func movePromptErrLocked(la *liveSession) error {
	if la.moving {
		return errSessionMoving
	}
	if _, _, _, moved := protocol.SessionMovedTo(la.snap); moved {
		return ErrSessionMoved
	}
	return nil
}

// MoveBlocker returns the session and why it cannot move now, or a nil blocker when it is idle with no turn, prompt, approval or question pending and was not moved already.
func (m *Manager) MoveBlocker(sessionID string) (protocol.SessionSnapshot, *protocol.SessionMoveBlocker, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, nil, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	return la.snap, moveBlockerLocked(la), nil
}

func moveBlockerLocked(la *liveSession) *protocol.SessionMoveBlocker {
	s := la.snap
	if _, _, host, moved := protocol.SessionMovedTo(s); moved {
		return &protocol.SessionMoveBlocker{Code: protocol.SessionMoveBlockMoved, Detail: host}
	}
	// A message taken from the queue that has not started yet is in neither the queue nor a turn.
	busy := la.moving || la.rewinding || la.cancelTurn != nil || la.handover != nil ||
		s.Status == protocol.SessionStatusRunning || s.Status == protocol.SessionStatusInitializing ||
		len(s.QueuedMessages) > 0 || len(s.LaterMessages) > 0 || len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0
	if busy {
		return &protocol.SessionMoveBlocker{Code: protocol.SessionMoveBlockBusy, Detail: string(s.Status)}
	}
	return nil
}

// BeginMove holds prompts off the session while the destination imports it. It fails when the session stopped being movable or changed since its snapshot was packed at lastSeq, which is how a message sent during the transfer cancels the move.
func (m *Manager) BeginMove(sessionID string, lastSeq int64) error {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	defer la.mu.Unlock()
	if b := moveBlockerLocked(la); b != nil || la.snap.LastSequence != lastSeq {
		return errors.New("the session changed while it was being sent; the move was canceled")
	}
	la.moving = true
	return nil
}

// EndMove lets the session take prompts again. With a destination link (a moved, not copied, session) it first marks the session read-only with LabelMovedTo; a copy or failed move leaves it as it was.
func (m *Manager) EndMove(sessionID, movedTo, hostName string) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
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
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}

// MoveTimeline returns the items of the session's active timeline as a move carries them. Checkpoint refs name snapshots that exist only in the source repository, so they are dropped; the per-turn diff stats stay.
func (m *Manager) MoveTimeline(sessionID string) ([]protocol.TimelineItem, error) {
	rows, err := m.activeTimeline(sessionID)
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

// MovedSession is a session arriving from another host.
type MovedSession struct {
	// SessionID is the new session's ID, derived from the copy ID so a repeated import cannot create a second session.
	SessionID      string
	WorkspaceID    string
	Cwd            string
	Source         protocol.SessionSnapshot
	SourceServerID string
	SourceHostName string
	Items          []protocol.TimelineItem
	// Copy says that the source goes on too, so this session is another task.
	Copy bool
}

// ImportMoved creates the session that continues a conversation moved from another host: the source's provider, model, thinking option and title, a mode no more permissive than approval-asking default, the copied timeline, and a context handoff for its first turn. No turn starts.
func (m *Manager) ImportMoved(in MovedSession) (protocol.SessionSnapshot, error) {
	src := in.Source
	labels := map[string]string{protocol.LabelContinuedFrom: protocol.SessionMoveLink(in.SourceServerID, src.ID)}
	if !in.Copy {
		labels[protocol.LabelTaskID] = protocol.TaskIDOf(src)
		for _, k := range []string{protocol.LabelTaskKey, protocol.LabelDispatchedBy} {
			if v := src.Labels[k]; v != "" {
				labels[k] = v
			}
		}
	}
	created, err := m.create(protocol.CreateSessionRequest{
		SessionID:   in.SessionID,
		WorkspaceID: in.WorkspaceID,
		Cwd:         in.Cwd,
		Config: protocol.SessionConfig{
			Provider:       src.Provider,
			Model:          src.Model,
			Mode:           protocol.ClampSessionMode(src.Mode, protocol.SessionModeDefault),
			ThinkingOption: src.ThinkingOption,
			Title:          src.Title,
			TitleSource:    src.TitleSource,
			Labels:         labels,
		},
	}, "", false, true)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	copied, err := m.store.AppendTimelineRows(created.ID, created.Epoch, in.Items)
	if err != nil {
		return created, err
	}

	budget := m.handoffBudgetTokens(created.Provider, created.Model)
	header := chatHistoryHeader(chatHistoryContinued, src.Title, src.Cwd)
	if host := trimMetadata(in.SourceHostName); host != "" {
		header += "\nSource host: " + host
	}
	handoff := BuildContextHandoff(copied, ContextHandoffOptions{SessionID: created.ID, BudgetTokens: budget, Mode: HandoffFull, Header: header})
	m.mu.RLock()
	la := m.sessions[created.ID]
	m.mu.RUnlock()
	la.mu.Lock()
	if len(copied) > 0 {
		la.snap.LastSequence = copied[len(copied)-1].Sequence
	}
	la.snap.LastUserText, la.snap.LastAssistantText = src.LastUserText, src.LastAssistantText
	m.setPendingHandoffLocked(la, handoff)
	saved, err := m.store.SaveSession(la.snap)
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

// ProposeMove records a move the session asked for, shown as a confirmation card until the user starts or dismisses it.
func (m *Manager) ProposeMove(sessionID string, p protocol.SessionMoveProposal) (protocol.SessionSnapshot, error) {
	if p.Mode != protocol.SessionMoveModeMove && p.Mode != protocol.SessionMoveModeCopy {
		return protocol.SessionSnapshot{}, fmt.Errorf("unknown move mode %q (want move or copy)", p.Mode)
	}
	p.Reason = strings.TrimSpace(p.Reason)
	p.RequestedAt = time.Now().UTC()
	return m.setMoveProposal(sessionID, &p)
}

// DismissMoveProposal withdraws the move the session proposed.
func (m *Manager) DismissMoveProposal(sessionID string) (protocol.SessionSnapshot, error) {
	return m.setMoveProposal(sessionID, nil)
}

func (m *Manager) setMoveProposal(sessionID string, p *protocol.SessionMoveProposal) (protocol.SessionSnapshot, error) {
	m.mu.RLock()
	la, ok := m.sessions[sessionID]
	m.mu.RUnlock()
	if !ok {
		return protocol.SessionSnapshot{}, fmt.Errorf("session %q not found", sessionID)
	}
	la.mu.Lock()
	if p != nil {
		if _, _, _, moved := protocol.SessionMovedTo(la.snap); moved {
			la.mu.Unlock()
			return protocol.SessionSnapshot{}, ErrSessionMoved
		}
	}
	la.snap.MoveProposal = p
	saved, err := m.store.SaveSession(la.snap)
	if err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	m.broadcastUpdate(saved)
	return saved, nil
}
