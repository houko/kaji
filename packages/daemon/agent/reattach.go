//go:build !js

package agent

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Reattaching: a provider session that runs in a worker process outlives the daemon. The next daemon finds the worker, keeps the agent running and applies the turn's events from the start. The rows those events already produced are used again, so the timeline shows every message once. Until everything that happened in between is applied, prompts wait in the agent's queue.

// resumeOnStartupLabel marks an agent whose turn a closing daemon ended; the next one asks the agent to continue.
const resumeOnStartupLabel = "resume_on_startup"

// survivingSession reports whether the session of an agent loaded at daemon start goes on in a worker (live), and whether its active turn does too (resumes).
func (m *Manager) survivingSession(a *protocol.AgentSnapshot) (live, resumes bool) {
	if m.registry == nil || m.registry.Sessions() == nil {
		return false, false
	}
	turns, ok := m.registry.Sessions().LiveTurns(a.ID)
	if !ok {
		return false, false
	}
	if a.Status != protocol.AgentStatusRunning || a.ActiveTurnID == "" {
		return true, false
	}
	for _, t := range turns {
		if t.ID == a.ActiveTurnID {
			delete(a.Labels, resumeOnStartupLabel)
			return true, true
		}
	}
	return true, false
}

// ReattachSessions takes up the sessions that outlived the previous daemon. Call it once, when everything a turn needs is set up.
func (m *Manager) ReattachSessions() {
	reg := m.getRegistry()
	if reg == nil || reg.Sessions() == nil {
		return
	}
	host := reg.Sessions()
	host.Prune(func(agentID string) bool { return !m.Gone(agentID) })
	m.mu.RLock()
	var live []*liveAgent
	for _, la := range m.agents {
		la.mu.Lock()
		if la.reattaching {
			live = append(live, la)
		}
		la.mu.Unlock()
	}
	m.mu.RUnlock()
	for _, la := range live {
		m.reattach(la, host)
	}
}

func (m *Manager) reattach(la *liveAgent, host providers.SessionHost) {
	la.mu.Lock()
	snap := la.snap
	sysPrompt := la.systemPrompt
	env := la.env
	la.mu.Unlock()
	turns, _ := host.LiveTurns(snap.ID)
	active := ""
	for _, t := range turns {
		switch {
		case t.Autonomous:
			// The session announces it (see resumeAutonomousTurn).
		case t.ID == snap.ActiveTurnID:
			active = t.ID
		default:
			// Its outcome was stored, but the daemon ended before it could say so.
			host.DiscardTurn(snap.ID, t.ID)
		}
	}
	if active != "" {
		m.resumeTurn(la, snap, sysPrompt, env, active, host)
	}
	// Work that outlived its turn asks for permissions through a request of its own.
	host.ResumeSession(m.turnRequest(la, snap, sysPrompt, env, "", m.newSink(la, snap, "")), func() { m.reattached(la) })
}

// reattached ends the hold on la's prompts once its worker's past events are applied.
func (m *Manager) reattached(la *liveAgent) {
	la.mu.Lock()
	la.reattaching = false
	held := la.reattachHeld
	la.reattachHeld = false
	id := la.snap.ID
	la.mu.Unlock()
	if held {
		if m.turnHold.Load() {
			m.noteHeld(id)
			return
		}
		go m.resumeHeld(id)
	}
}

// resumeTurn takes up a turn the daemon had started before it went away.
func (m *Manager) resumeTurn(la *liveAgent, snap protocol.AgentSnapshot, sysPrompt string, env map[string]string, turnID string, host providers.SessionHost) {
	ctx, sink, rows, startedAt := m.adoptTurn(la, snap, turnID)
	req := m.turnRequest(la, snap, sysPrompt, env, turnID, sink)
	if strings.HasPrefix(turnID, compactTurnPrefix) {
		for _, row := range rows {
			if row.Item.Type == protocol.TimelineCompaction && row.Item.Compaction != nil {
				m.watchCompaction(la, snap.ID, turnID, row, startedAt)
				go func() {
					res, err := host.ResumeTurn(ctx, req, sink)
					m.endCompaction(la, snap, sink, row, startedAt, res, err)
				}()
				return
			}
		}
	}
	m.watchTurn(la, snap.ID, turnID, nil)
	m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
	steerCh, stopSteering := m.openSteering(la, snap.Provider, rows)
	req.SteerCh = steerCh
	go func() {
		defer stopSteering()
		res, err := host.ResumeTurn(ctx, req, sink)
		m.endTurn(la, snap, sink, startedAt, res, err, m.lifecycleHooks())
	}()
}

// adoptTurn restores what the manager keeps in memory about the running turn turnID. The returned sink continues with the rows the turn already has.
func (m *Manager) adoptTurn(la *liveAgent, snap protocol.AgentSnapshot, turnID string) (context.Context, *managerSink, []protocol.TimelineRow, time.Time) {
	rows, err := m.store.TurnRows(snap.ID, turnID)
	if err != nil {
		log.Printf("agent %s: read the rows of turn %s: %v", snap.ID, turnID, err)
	}
	startedAt := time.Now()
	var cp *turnCheckpoint
	if len(rows) > 0 {
		startedAt = rows[0].Timestamp
		if ref := rows[0].Item.CheckpointRef; ref != "" {
			cp = &turnCheckpoint{turnID: turnID, startRef: ref, promptRow: &rows[0]}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	la.mu.Lock()
	la.cancelTurn = cancel
	la.turnStartedAt = startedAt
	if la.snap.TurnStartedAt == nil {
		// An older daemon started the turn without saying when.
		la.snap.TurnStartedAt = &startedAt
	}
	la.turnCP = cp
	la.beginTurnUsageLocked()
	la.mu.Unlock()
	if cp != nil {
		m.markSharedCheckout(la, cp, snap.ID, snap.Cwd)
	}
	sink := m.newSink(la, snap, turnID)
	sink.resume(rows)
	return ctx, sink, rows, startedAt
}

// resumeAutonomousTurn accepts a turn the harness started on its own under turnID. While the agent reattaches, the turn may have started, or even ended, before this daemon did.
func (m *Manager) resumeAutonomousTurn(agentID, turnID string) (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	la, ok := m.lookup(agentID)
	if !ok {
		return nil, nil, nil, false
	}
	for {
		la.mu.Lock()
		if !la.reattaching {
			la.mu.Unlock()
			return m.startAutonomousTurn(agentID, turnID)
		}
		if la.snap.Status != protocol.AgentStatusRunning {
			la.mu.Unlock()
			break
		}
		if la.snap.ActiveTurnID == turnID {
			snap := la.snap
			la.mu.Unlock()
			ctx, sink, _, startedAt := m.adoptTurn(la, snap, turnID)
			m.watchTurn(la, agentID, turnID, nil)
			m.watchTurnLimits(la, snap, turnID, "", m.limitConfig())
			la.mu.Lock()
			cancel := la.cancelTurn
			la.mu.Unlock()
			return ctx, sink, m.autonomousDone(la, snap, sink, cancel, startedAt), true
		}
		// The turn before it is still being settled.
		settled := make(chan struct{})
		la.finishChans = append(la.finishChans, settled)
		la.mu.Unlock()
		<-settled
	}
	if rows, err := m.store.TurnRows(agentID, turnID); err != nil || len(rows) > 0 {
		// The previous daemon settled it.
		return nil, nil, nil, false
	}
	return m.startAutonomousTurn(agentID, turnID)
}

// leaveTurn stops watching a turn that goes on without this daemon.
func (m *Manager) leaveTurn(agentID, turnID string) {
	m.settleTurnWatch(agentID, turnID)
	m.turnLimitsReturned(agentID, turnID)
}

// resume makes the sink continue with the rows its turn already has.
func (s *managerSink) resume(rows []protocol.TimelineRow) {
	s.earlier = append([]protocol.TimelineRow(nil), rows...)
	s.shown = make(map[int64]string)
	for _, r := range rows {
		s.shown[r.Sequence] = r.Item.Text
	}
}

// addRowLocked stores a row of the turn, or takes the row over that the same event produced before a daemon restart.
func (s *managerSink) addRowLocked(item protocol.TimelineItem) (protocol.TimelineRow, error) {
	if s.turnCut() {
		// Nothing settles the rows a turn that was cut short still gets.
		settleOpenRow(&item)
	}
	for i, row := range s.earlier {
		if !sameEvent(row.Item, item) {
			continue
		}
		s.earlier = append(s.earlier[:i:i], s.earlier[i+1:]...)
		if item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning {
			row.Item.Text = item.Text
			row.Item.Streaming = item.Streaming
			return row, s.mgr.store.UpdateTimelineRow(row)
		}
		return row, nil
	}
	return s.mgr.store.AppendTimelineRow(s.agentID, s.epoch, item)
}

// sameEvent reports whether an earlier row is what item would become. Events repeat in their original order, so the first match is the right one.
func sameEvent(earlier, item protocol.TimelineItem) bool {
	if earlier.Type != item.Type {
		return false
	}
	switch item.Type {
	case protocol.TimelineToolCall:
		return earlier.CallID == item.CallID
	case protocol.TimelineNotification:
		return earlier.Severity == item.Severity && earlier.Text == item.Text
	}
	return true
}

// newTextLocked returns the part of text, just added to row, that clients have not received before a restart.
func (s *managerSink) newTextLocked(row *protocol.TimelineRow, text string) string {
	known := len(s.shown[row.Sequence])
	total := len(row.Item.Text)
	switch {
	case known >= total:
		return ""
	case total-len(text) >= known:
		return text
	}
	return row.Item.Text[known:]
}

var _ providers.AutonomousTurnResumer = (*agentReporter)(nil)
