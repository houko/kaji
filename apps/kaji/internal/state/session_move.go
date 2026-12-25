package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionMoveState drives the Continue on host sheet (T3 Code's "Continue on another machine", Cindy's task migration dialog): the session and destination picked, the daemon's estimate of what moves, and the move started from it with its progress.
type SessionMoveState struct {
	app *AppState

	// SessionID is the session the sheet moves; the sheet is open while it is set.
	SessionID  *core.Signal[string]
	HostID     *core.Signal[string]
	Mode       *core.Signal[string]
	AddProject *core.Signal[bool]

	Estimate    *core.Signal[*protocol.SessionMoveEstimate]
	EstimateErr *core.Signal[string]
	Estimating  *core.Signal[bool]
	// Move is the move started from the sheet, updated by session.move.progress.
	Move *core.Signal[*protocol.SessionMoveSnapshot]

	estimateSeq int
}

func newSessionMoveState(cx *core.Scope, app *AppState) *SessionMoveState {
	m := &SessionMoveState{
		app:         app,
		SessionID:   core.NewSignal(cx, ""),
		HostID:      core.NewSignal(cx, ""),
		Mode:        core.NewSignal(cx, protocol.SessionMoveModeMove),
		AddProject:  core.NewSignal(cx, false),
		Estimate:    core.NewSignal(cx, (*protocol.SessionMoveEstimate)(nil)),
		EstimateErr: core.NewSignal(cx, ""),
		Estimating:  core.NewSignal(cx, false),
		Move:        core.NewSignal(cx, (*protocol.SessionMoveSnapshot)(nil)),
	}
	// A sheet opened before the daemon's hosts arrived, or while none was online, picks the first online host as one comes, as Open would have.
	cx.Effect(func() {
		hosts := m.Hosts()
		if m.SessionID.Get() == "" || m.HostID.Get() != "" {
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

// Hosts lists the connected hosts of the active daemon a session can move to. Reactive.
func (m *SessionMoveState) Hosts() []protocol.ConnectedHost {
	var out []protocol.ConnectedHost
	for _, h := range m.app.HubHosts.Get() {
		if !h.Disabled {
			out = append(out, h)
		}
	}
	return out
}

// Open shows the sheet for sessionID with hostID and mode chosen; an empty hostID picks the first online host and an empty mode moves.
func (m *SessionMoveState) Open(sessionID, hostID, mode string) {
	if sessionID == "" {
		return
	}
	if mode == "" {
		mode = protocol.SessionMoveModeMove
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
	m.SessionID.Set(sessionID)
	m.Refresh()
}

// Close hides the sheet; a move keeps running on the daemon.
func (m *SessionMoveState) Close() {
	m.SessionID.Set("")
	m.estimateSeq++
	m.Estimate.Set(nil)
	m.EstimateErr.Set("")
	m.Estimating.Set(false)
}

// SetHost picks the destination and estimates again.
func (m *SessionMoveState) SetHost(hostID string) {
	m.HostID.Set(hostID)
	m.Refresh()
}

// Refresh asks the daemon for a fresh estimate of the sheet's session and destination; an older answer that arrives late is dropped.
func (m *SessionMoveState) Refresh() {
	cl := m.app.Client()
	sessionID, hostID := m.SessionID.GetUntracked(), m.HostID.GetUntracked()
	m.estimateSeq++
	seq := m.estimateSeq
	m.Estimate.Set(nil)
	m.EstimateErr.Set("")
	if cl == nil || sessionID == "" || hostID == "" {
		m.Estimating.Set(false)
		return
	}
	m.Estimating.Set(true)
	req := protocol.SessionMoveRequest{SessionID: sessionID, HostID: hostID, Mode: m.Mode.GetUntracked()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		est, err := cl.EstimateSessionMove(ctx, req)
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
func (m *SessionMoveState) CanStart() bool {
	est := m.Estimate.Get()
	return est != nil && !m.Estimating.Get() && !est.Blocked(m.AddProject.Get())
}

// Start runs the move the sheet shows.
func (m *SessionMoveState) Start() {
	cl := m.app.Client()
	if cl == nil || !m.CanStart() {
		return
	}
	req := protocol.SessionMoveRequest{SessionID: m.SessionID.GetUntracked(), HostID: m.HostID.GetUntracked(), Mode: m.Mode.GetUntracked(), AddProject: m.AddProject.GetUntracked()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snap, err := cl.StartSessionMove(ctx, req)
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
func (m *SessionMoveState) Cancel() {
	cl := m.app.Client()
	mv := m.Move.GetUntracked()
	if cl == nil || mv == nil || !mv.Cancelable() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.CancelSessionMove(ctx, mv.ID); err != nil {
			m.app.Scope.Post(func() { m.app.NotifyError(err.Error()) })
		}
	}()
}

// Retry returns a failed or canceled move's sheet to a fresh estimate.
func (m *SessionMoveState) Retry() {
	m.Move.Set(nil)
	m.Refresh()
}

// Review opens the sheet for the move a session proposed.
func (m *SessionMoveState) Review(sessionID string, p protocol.SessionMoveProposal) {
	m.Open(sessionID, p.HostID, p.Mode)
}

// DismissProposal declines the move a session proposed.
func (m *SessionMoveState) DismissProposal(sessionID string) {
	cl := m.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.DismissSessionMoveProposal(ctx, sessionID); err != nil {
			m.app.Scope.Post(func() { m.app.NotifyError(err.Error()) })
		}
	}()
}

// applyProgress stores a session.move.progress push for the sheet's move (runs on the UI goroutine).
func (m *SessionMoveState) applyProgress(snap protocol.SessionMoveSnapshot) {
	cur := m.Move.GetUntracked()
	if cur != nil && cur.ID == snap.ID || cur == nil && snap.SessionID == m.SessionID.GetUntracked() && !snap.Finished() {
		m.Move.Set(&snap)
	}
}

// OpenMovedSession switches to the connected host a session moved to and selects the session that continues it once that host's sessions are loaded.
func (m *SessionMoveState) OpenMovedSession(serverID, sessionID string) {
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
				for _, a := range app.Sessions.GetUntracked() {
					if a.ID == sessionID {
						if a.WorkspaceID != "" && app.SelectedWorkspaceID.GetUntracked() != a.WorkspaceID {
							app.SelectWorkspace(a.WorkspaceID)
						}
						app.SelectSession(sessionID)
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

// SelectedSessionMoved reports whether the selected session moved to another host and is read-only. Reactive.
func (s *AppState) SelectedSessionMoved() bool {
	ag := s.SelectedSession()
	if ag == nil {
		return false
	}
	_, _, _, moved := protocol.SessionMovedTo(*ag)
	return moved
}
