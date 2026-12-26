//go:build !js

package session

import (
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent keeps its own copy of each conversation and can lose it: Claude Code deletes transcripts after a month, and a user may clear the folder or move to another machine. Kaji still has the timeline, so the session goes on in a new conversation that starts with the chat history (after Alma's "session not found" recovery).

func lostSession(err error) bool {
	var lost *providers.SessionLostError
	return errors.As(err, &lost)
}

// startOver turns req, whose conversation the agent no longer has, into the same request for a new one that starts with the chat history, and says so in the timeline. midTurn includes the running turn in that history, for a prompt that continues it. It returns false when there is no history to go on with or the turn was stopped.
func (m *Manager) startOver(la *liveSession, sink *managerSink, req *providers.TurnRequest, midTurn bool) bool {
	rows, err := m.activeTimeline(sink.sessionID)
	if err != nil {
		log.Printf("session %s: read timeline for a lost agent session: %v", sink.sessionID, err)
		return false
	}
	if !midTurn {
		rows = slices.DeleteFunc(rows, func(r protocol.TimelineRow) bool { return r.Item.TurnID == sink.turnID })
	}
	la.mu.Lock()
	provider := la.snap.Provider
	la.mu.Unlock()
	handoff := chatHistoryHandoff(sink.sessionID, m.handoffBudgetTokens(provider, req.Model), rows, chatHistoryLost, 0, "", "")
	if handoff == "" {
		return false
	}

	la.mu.Lock()
	if la.deleted || la.snap.ActiveTurnID != sink.turnID {
		la.mu.Unlock()
		return false
	}
	// A handoff the prompt already carries, such as what a parked session missed, is part of the whole history.
	req.Prompt = handoff + strings.TrimPrefix(req.Prompt, la.handoffInFlight)
	req.Resume = nil
	la.snap.Persistence = nil
	m.setPendingHandoffLocked(la, handoff)
	la.handoffInFlight = handoff
	if saved, err := m.store.SaveSession(la.snap); err == nil {
		la.snap = saved
	}
	la.mu.Unlock()
	sink.notice(protocol.TimelineItem{
		Type:       protocol.TimelineCompaction,
		ID:         "cmp-" + uuid.NewString()[:8],
		Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionHandoff, SessionLost: true},
	})
	return true
}

// leaveLostSessionLocked drops the agent session a turn or compaction failed on because the agent no longer has it, so the next prompt starts a new one with the chat history. It reports whether there is any history to start with. The caller holds la.mu.
func (m *Manager) leaveLostSessionLocked(la *liveSession, err error) bool {
	if !lostSession(err) {
		return false
	}
	la.snap.Persistence = nil
	rows, err := m.activeTimeline(la.snap.ID)
	if err != nil {
		log.Printf("session %s: read timeline for a lost agent session: %v", la.snap.ID, err)
	}
	handoff := chatHistoryHandoff(la.snap.ID, m.handoffBudgetTokens(la.snap.Provider, la.snap.Model), rows, chatHistoryLost, 0, "", "")
	m.setPendingHandoffLocked(la, handoff)
	return handoff != ""
}
