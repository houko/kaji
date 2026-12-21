package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentMoveState drives the Continue on host sheet (T3 Code's "Continue on another machine", Cindy's task migration dialog): the agent and destination picked, the daemon's estimate of what moves, and the move started from it with its progress.
type AgentMoveState struct {
	app *AppState

	// AgentID is the agent the sheet moves; the sheet is open while it is set.
	AgentID    *core.Signal[string]
	HostID     *core.Signal[string]
	Mode       *core.Signal[string]
	AddProject *core.Signal[bool]

	Estimate    *core.Signal[*protocol.AgentMoveEstimate]
	EstimateErr *core.Signal[string]
	Estimating  *core.Signal[bool]
	// Move is the move started from the sheet, updated by agent.move.progress.
	Move *core.Signal[*protocol.AgentMoveSnapshot]

	estimateSeq int
}

func newAgentMoveState(cx *core.Scope, app *AppState) *AgentMoveState {
	m := &AgentMoveState{
		app:         app,
		AgentID:     core.NewSignal(cx, ""),
		HostID:      core.NewSignal(cx, ""),
		Mode:        core.NewSignal(cx, protocol.AgentMoveModeMove),
		AddProject:  core.NewSignal(cx, false),
		Estimate:    core.NewSignal(cx, (*protocol.AgentMoveEstimate)(nil)),
		EstimateErr: core.NewSignal(cx, ""),
		Estimating:  core.NewSignal(cx, false),
		Move:        core.NewSignal(cx, (*protocol.AgentMoveSnapshot)(nil)),
	}
	// A sheet opened before the daemon's hosts arrived, or while none was online, picks the first online host as one comes, as Open would have.
	cx.Effect(func() {
		hosts := m.Hosts()
		if m.AgentID.Get() == "" || m.HostID.Get() != "" {
			return
		}
		for _, h := range hosts {
			if h.Status == "online" {
				cx.Untrack(func() { m.SetHost(h.ID) })
				return
			}
		}
	})
	return m
}

// Hosts lists the connected hosts of the active daemon an agent can move to. Reactive.
func (m *AgentMoveState) Hosts() []protocol.ConnectedHost {
	var out []protocol.ConnectedHost
	for _, h := range m.app.HubHosts.Get() {
		if !h.Disabled {
			out = append(out, h)
		}
	}
	return out
}

// Open shows the sheet for agentID with hostID and mode chosen; an empty hostID picks the first online host and an empty mode moves.
func (m *AgentMoveState) Open(agentID, hostID, mode string) {
	if agentID == "" {
		return
	}
	if mode == "" {
		mode = protocol.AgentMoveModeMove
	}
	if hostID == "" {
		for _, h := range m.Hosts() {
			if h.Status == "online" {
				hostID = h.ID
				break
			}
		}
	}
	m.Move.Set(nil)
	m.AddProject.Set(false)
	m.Mode.Set(mode)
	m.HostID.Set(hostID)
	m.AgentID.Set(agentID)
	m.Refresh()
}

// Close hides the sheet; a move keeps running on the daemon.
func (m *AgentMoveState) Close() {
	m.AgentID.Set("")
	m.estimateSeq++
	m.Estimate.Set(nil)
	m.EstimateErr.Set("")
	m.Estimating.Set(false)
}

// SetHost picks the destination and estimates again.
func (m *AgentMoveState) SetHost(hostID string) {
	m.HostID.Set(hostID)
	m.Refresh()
}

// Refresh asks the daemon for a fresh estimate of the sheet's agent and destination; an older answer that arrives late is dropped.
func (m *AgentMoveState) Refresh() {
	cl := m.app.Client()
	agentID, hostID := m.AgentID.GetUntracked(), m.HostID.GetUntracked()
	m.estimateSeq++
	seq := m.estimateSeq
	m.Estimate.Set(nil)
	m.EstimateErr.Set("")
	if cl == nil || agentID == "" || hostID == "" {
		m.Estimating.Set(false)
		return
	}
	m.Estimating.Set(true)
	req := protocol.AgentMoveRequest{AgentID: agentID, HostID: hostID, Mode: m.Mode.GetUntracked()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		est, err := cl.EstimateAgentMove(ctx, req)
		m.app.Scope.Post(func() {
			if seq != m.estimateSeq {
				return
			}
			m.Estimating.Set(false)
			if err != nil {
				m.EstimateErr.Set(err.Error())
				return
			}
			m.Estimate.Set(&est)
		})
	}()
}

// CanStart reports whether the estimate allows the move with the current choices. Reactive.
func (m *AgentMoveState) CanStart() bool {
	est := m.Estimate.Get()
	return est != nil && !m.Estimating.Get() && !est.Blocked(m.AddProject.Get())
}

// Start runs the move the sheet shows.
func (m *AgentMoveState) Start() {
	cl := m.app.Client()
	if cl == nil || !m.CanStart() {
		return
	}
	req := protocol.AgentMoveRequest{AgentID: m.AgentID.GetUntracked(), HostID: m.HostID.GetUntracked(), Mode: m.Mode.GetUntracked(), AddProject: m.AddProject.GetUntracked()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snap, err := cl.StartAgentMove(ctx, req)
		m.app.Scope.Post(func() {
			if err != nil {
				m.app.NotifyError(err.Error())
				return
			}
			// A progress event may already have arrived; keep the newer state.
			if cur := m.Move.GetUntracked(); cur == nil || cur.ID != snap.ID {
				m.Move.Set(&snap)
			}
		})
	}()
}

// Cancel stops the running move before the destination starts importing it.
func (m *AgentMoveState) Cancel() {
	cl := m.app.Client()
	mv := m.Move.GetUntracked()
	if cl == nil || mv == nil || !mv.Cancelable() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.CancelAgentMove(ctx, mv.ID); err != nil {
			m.app.Scope.Post(func() { m.app.NotifyError(err.Error()) })
		}
	}()
}

// Retry returns a failed or canceled move's sheet to a fresh estimate.
func (m *AgentMoveState) Retry() {
	m.Move.Set(nil)
	m.Refresh()
}

// Review opens the sheet for the move an agent proposed.
func (m *AgentMoveState) Review(agentID string, p protocol.AgentMoveProposal) {
	m.Open(agentID, p.HostID, p.Mode)
}

// DismissProposal declines the move an agent proposed.
func (m *AgentMoveState) DismissProposal(agentID string) {
	cl := m.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.DismissAgentMoveProposal(ctx, agentID); err != nil {
			m.app.Scope.Post(func() { m.app.NotifyError(err.Error()) })
		}
	}()
}

// applyProgress stores an agent.move.progress push for the sheet's move (runs on the UI goroutine).
func (m *AgentMoveState) applyProgress(snap protocol.AgentMoveSnapshot) {
	cur := m.Move.GetUntracked()
	if cur != nil && cur.ID == snap.ID || cur == nil && snap.AgentID == m.AgentID.GetUntracked() && !snap.Finished() {
		m.Move.Set(&snap)
	}
}

// OpenMovedAgent switches to the connected host an agent moved to and selects the agent that continues it once that host's agents are loaded.
func (m *AgentMoveState) OpenMovedAgent(serverID, agentID string) {
	app := m.app
	var host *protocol.ConnectedHost
	for _, h := range app.HubHosts.GetUntracked() {
		if h.ServerID == serverID || h.ID == serverID {
			cp := h
			host = &cp
			break
		}
	}
	if host == nil {
		return
	}
	m.Close()
	app.ConnectToHubHost(*host)
	startNav := app.ActiveNav.GetUntracked()
	go func() {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			found := make(chan bool, 1)
			app.Scope.Post(func() {
				if app.ActiveNav.GetUntracked() != startNav {
					found <- true
					return
				}
				for _, a := range app.Agents.GetUntracked() {
					if a.ID == agentID {
						if a.WorkspaceID != "" && app.SelectedWorkspaceID.GetUntracked() != a.WorkspaceID {
							app.SelectWorkspace(a.WorkspaceID)
						}
						app.SelectAgent(agentID)
						found <- true
						return
					}
				}
				found <- false
			})
			select {
			case ok := <-found:
				if ok {
					return
				}
			case <-time.After(2 * time.Second):
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	}()
}

// SelectedAgentMoved reports whether the selected agent moved to another host and is read-only. Reactive.
func (s *AppState) SelectedAgentMoved() bool {
	ag := s.SelectedAgent()
	if ag == nil {
		return false
	}
	_, _, _, moved := protocol.AgentMovedTo(*ag)
	return moved
}
