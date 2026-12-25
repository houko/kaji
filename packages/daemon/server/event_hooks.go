//go:build !js

package server

import (
	"context"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// eventHookIdleDelay is how long a session must stay idle before the webhook says so: between a turn and the queued message, goal turn or compaction that follows it, the session reads as idle for a moment.
	eventHookIdleDelay = time.Second
	// eventHookCloseGrace is how long a closing daemon still sends queued events.
	eventHookCloseGrace = 2 * time.Second
)

// eventHooks turns what sessions and the host do into events of the outbound webhook (protocol.EventWebhookConfig).
type eventHooks struct {
	d      *Daemon
	sender *eventhooks.Sender
	unsub  func()

	mu     sync.Mutex
	states map[string]string
	// idle holds the timers of sessions that turned idle but are not reported yet.
	idle map[string]*time.Timer

	// The last reported pressure; only the resource monitor's callback uses them, one call at a time.
	pressureKind, pressureLevel string
}

// startEventHooks follows the sessions from their current state on, so a daemon start reports no changes by itself. It runs without a configured webhook too, as one can be set at any time.
func (d *Daemon) startEventHooks() {
	h := &eventHooks{
		d:             d,
		sender:        eventhooks.New(d.cfgMgr.ServerID(), func() protocol.EventWebhookConfig { return d.cfgMgr.Config().EventWebhook }, d.logger()),
		states:        map[string]string{},
		idle:          map[string]*time.Timer{},
		pressureLevel: protocol.PressureNone,
	}
	for _, snap := range d.sessions.List("", true) {
		h.states[snap.ID] = protocol.SessionHookState(snap)
	}
	h.unsub = d.sessions.Subscribe("event-hooks", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) { h.sessionChanged(snap.ID, false) },
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type != protocol.StreamTurnStarted {
				return
			}
			if snap, ok := d.sessions.Get(ev.SessionID); ok {
				h.sender.Emit(protocol.HookEvent{Type: protocol.HookSessionStarted, Session: webhookSession(snap), Turn: &protocol.HookTurn{ID: ev.TurnID}})
			}
		},
		OnTurnSettled: h.turnSettled,
		OnDeleted: func(sessionID string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.stopIdleLocked(sessionID)
			delete(h.states, sessionID)
		},
	})
	d.eventHooks = h
}

// close stops the events. The daemon calls it before it stops anything else, so the turns that a restart interrupts are not reported as ended.
func (h *eventHooks) close() {
	h.unsub()
	h.mu.Lock()
	for id := range h.idle {
		h.stopIdleLocked(id)
	}
	h.mu.Unlock()
	h.sender.Close(eventHookCloseGrace)
}

func (h *eventHooks) stopIdleLocked(sessionID string) {
	if t := h.idle[sessionID]; t != nil {
		t.Stop()
		delete(h.idle, sessionID)
	}
}

func webhookSession(a protocol.SessionSnapshot) *protocol.HookSession {
	return &protocol.HookSession{ID: a.ID, Title: a.Title, WorkspaceID: a.WorkspaceID, ParentSessionID: a.ParentSessionID, Provider: a.Provider, Model: a.Model}
}

func (h *eventHooks) turnSettled(ev session.TurnSettled) {
	typ, turn := protocol.HookSessionFinished, &protocol.HookTurn{ID: ev.TurnID, Outcome: protocol.HookTurnCompleted, Continues: ev.Continues}
	switch {
	case ev.Failed:
		typ, turn.Outcome, turn.Error = protocol.HookSessionFailed, protocol.HookTurnFailed, ev.Session.LastError
	case ev.Canceled:
		turn.Outcome = protocol.HookTurnCanceled
	}
	h.sender.Emit(protocol.HookEvent{Type: typ, Session: webhookSession(ev.Session), Turn: turn})
}

// sessionChanged reports the session's state when it is another than the last reported one. A session that turned idle is reported once it stayed so for eventHookIdleDelay (settled).
func (h *eventHooks) sessionChanged(sessionID string, settled bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// An older snapshot can arrive last, as in wireUpdateGate; the session's current one decides.
	snap, ok := h.d.sessions.Get(sessionID)
	if !ok {
		return
	}
	prev, known := h.states[sessionID]
	state := protocol.SessionHookState(snap)
	if known && state == protocol.HookStateIdle && state != prev && !settled {
		if h.idle[sessionID] == nil {
			h.idle[sessionID] = time.AfterFunc(eventHookIdleDelay, func() { h.sessionChanged(sessionID, true) })
		}
		return
	}
	h.stopIdleLocked(sessionID)
	if state == prev {
		return
	}
	h.states[sessionID] = state
	ev := protocol.HookEvent{Type: protocol.HookSessionState, Session: webhookSession(snap), State: state, PreviousState: prev}
	h.sender.Emit(ev)
	// A new session that waits for its first message did not become idle.
	if known && state == protocol.HookStateIdle {
		ev.Type = protocol.HookSessionIdle
		h.sender.Emit(ev)
	}
}

// hostPressure reports a sample of the resource monitor when the kind or the severity of the pressure changed.
func (h *eventHooks) hostPressure(p *protocol.HostPressure) {
	kind, level := "", protocol.PressureNone
	if p != nil {
		kind, level = p.Kind, p.Severity
	}
	if kind == h.pressureKind && level == h.pressureLevel {
		return
	}
	h.pressureKind, h.pressureLevel = kind, level
	if !h.sender.Wants(protocol.HookHostPressure) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.sender.Emit(protocol.HookEvent{Type: protocol.HookHostPressure, Host: &protocol.HookHost{Level: level, Pressure: p, Machine: h.d.resources.MachineStatus(ctx)}})
}
