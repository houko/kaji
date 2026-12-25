//go:build !js

package server

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// eventHookIdleDelay is how long an agent must stay idle before it is reported: between a turn and the queued message, goal turn or compaction that follows it, the agent reads as idle for a moment.
	eventHookIdleDelay = time.Second
	// eventLogSize is how many events a control center can catch up on after its link dropped.
	eventLogSize = 1024
)

// eventHooks logs what this daemon's agents and host do and passes it to the control centers: this daemon's own, and those of the daemons that watch it over their link.
type eventHooks struct {
	d     *Daemon
	unsub func()

	// mu is taken before logMu.
	mu     sync.Mutex
	agents map[string]protocol.ControlAgent
	// idle holds the timers of agents that turned idle but are not reported yet.
	idle map[string]*time.Timer
	load *protocol.HookLoad

	logMu    sync.Mutex
	closed   bool
	epoch    string
	seq      int64
	log      []protocol.ControlEvent
	watchers map[*wsClient]struct{}
}

// startEventHooks follows the agents from their current state on, so a daemon start reports no changes by itself.
func (d *Daemon) startEventHooks() {
	h := &eventHooks{d: d, agents: map[string]protocol.ControlAgent{}, idle: map[string]*time.Timer{}, epoch: uuid.NewString(), watchers: map[*wsClient]struct{}{}}
	for _, snap := range d.agents.List("", true) {
		h.agents[snap.ID] = controlAgent(snap)
	}
	d.control = newControlCenter(d, h.activeAgentsLocked())
	h.unsub = d.agents.Subscribe("event-hooks", agent.Listener{
		OnAgentUpdate: func(snap protocol.AgentSnapshot) { h.agentChanged(snap.ID, false) },
		OnStreamEvent: func(ev protocol.AgentStreamEvent) {
			if ev.Type != protocol.StreamTurnStarted {
				return
			}
			if snap, ok := d.agents.Get(ev.AgentID); ok {
				h.publish(protocol.HookEvent{Type: protocol.HookAgentStarted, Agent: webhookAgent(snap), Turn: &protocol.HookTurn{ID: ev.TurnID}})
			}
		},
		OnTurnSettled: h.turnSettled,
		OnDeleted: func(agentID string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.stopIdleLocked(agentID)
			a, ok := h.agents[agentID]
			delete(h.agents, agentID)
			if ok && a.State != protocol.HookStateArchived {
				h.publish(protocol.HookEvent{Type: protocol.HookAgentState, Agent: &a.HookAgent, State: protocol.HookStateArchived, PreviousState: a.State})
			}
		},
	})
	d.eventHooks = h
}

// close stops the events. The daemon calls it before it stops anything else, so the turns that a restart interrupts are not reported as ended.
func (h *eventHooks) close() {
	h.unsub()
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.idle {
		h.stopIdleLocked(id)
	}
	h.logMu.Lock()
	h.closed = true
	h.logMu.Unlock()
}

// publish logs ev and passes it on.
func (h *eventHooks) publish(ev protocol.HookEvent) {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	if h.closed {
		return
	}
	h.seq++
	ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	ce := protocol.ControlEvent{Epoch: h.epoch, Sequence: h.seq, Event: ev}
	if len(h.log) == eventLogSize {
		h.log = h.log[1:]
	}
	h.log = append(h.log, ce)
	h.d.control.localEvent(ev)
	for c := range h.watchers {
		c.mu.Lock()
		gone := c.closed
		c.mu.Unlock()
		if gone {
			delete(h.watchers, c)
			continue
		}
		h.d.sendEvent(c, protocol.MsgControlEvent, ce)
	}
}

// watch sends client every event from now on. The state and the missed events in the answer end where those begin.
func (h *eventHooks) watch(client *wsClient, req protocol.ControlWatchRequest) protocol.ControlWatchResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logMu.Lock()
	defer h.logMu.Unlock()
	h.watchers[client] = struct{}{}
	res := protocol.ControlWatchResponse{Epoch: h.epoch, Sequence: h.seq, Agents: h.activeAgentsLocked(), Load: h.load}
	missed := h.seq - req.After
	if req.Epoch == h.epoch && missed >= 0 && missed <= int64(len(h.log)) {
		res.Resumed = true
		res.Missed = append(res.Missed, h.log[int64(len(h.log))-missed:]...)
	}
	return res
}

func (h *eventHooks) activeAgentsLocked() []protocol.ControlAgent {
	out := []protocol.ControlAgent{}
	for _, a := range h.agents {
		if a.State != protocol.HookStateArchived {
			out = append(out, a)
		}
	}
	return out
}

func (h *eventHooks) stopIdleLocked(agentID string) {
	if t := h.idle[agentID]; t != nil {
		t.Stop()
		delete(h.idle, agentID)
	}
}

func controlAgent(a protocol.AgentSnapshot) protocol.ControlAgent {
	return protocol.ControlAgent{HookAgent: *webhookAgent(a), State: protocol.AgentHookState(a)}
}

func webhookAgent(a protocol.AgentSnapshot) *protocol.HookAgent {
	return &protocol.HookAgent{ID: a.ID, Title: a.Title, WorkspaceID: a.WorkspaceID, ParentAgentID: a.ParentAgentID, Provider: a.Provider, Model: a.Model}
}

func (h *eventHooks) turnSettled(ev agent.TurnSettled) {
	typ, turn := protocol.HookAgentFinished, &protocol.HookTurn{ID: ev.TurnID, Outcome: protocol.HookTurnCompleted, Continues: ev.Continues}
	switch {
	case ev.Failed:
		typ, turn.Outcome, turn.Error = protocol.HookAgentFailed, protocol.HookTurnFailed, ev.Agent.LastError
	case ev.Canceled:
		turn.Outcome = protocol.HookTurnCanceled
	}
	h.publish(protocol.HookEvent{Type: typ, Agent: webhookAgent(ev.Agent), Turn: turn})
}

// agentChanged reports the agent's state when it is another than the last reported one. An agent that turned idle is reported once it stayed so for eventHookIdleDelay (settled).
func (h *eventHooks) agentChanged(agentID string, settled bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// An older snapshot can arrive last, as in wireUpdateGate; the agent's current one decides.
	snap, ok := h.d.agents.Get(agentID)
	if !ok {
		return
	}
	last, known := h.agents[agentID]
	next := controlAgent(snap)
	prev, state := last.State, next.State
	if known && state == protocol.HookStateIdle && state != prev && !settled {
		if h.idle[agentID] == nil {
			h.idle[agentID] = time.AfterFunc(eventHookIdleDelay, func() { h.agentChanged(agentID, true) })
		}
		return
	}
	h.stopIdleLocked(agentID)
	if state == prev {
		return
	}
	h.agents[agentID] = next
	ev := protocol.HookEvent{Type: protocol.HookAgentState, Agent: &next.HookAgent, State: state, PreviousState: prev}
	h.publish(ev)
	// A new agent that waits for its first message did not become idle.
	if known && state == protocol.HookStateIdle {
		ev.Type = protocol.HookAgentIdle
		h.publish(ev)
	}
}

// hostPressure reports a sample of the resource monitor when the kind or the severity of the pressure changed. The monitor calls it one sample at a time.
func (h *eventHooks) hostPressure(p *protocol.HostPressure) {
	next := &protocol.HookLoad{Level: protocol.PressureNone, Pressure: p}
	if p != nil {
		next.Level = p.Severity
	}
	h.mu.Lock()
	last := h.load
	h.mu.Unlock()
	if last == nil {
		last = &protocol.HookLoad{Level: protocol.PressureNone}
	}
	if next.Level == last.Level && (p == nil || p.Kind == last.Pressure.Kind) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	machine := h.d.resources.MachineStatus(ctx)
	next.Machine = &machine
	h.mu.Lock()
	defer h.mu.Unlock()
	h.load = next
	h.publish(protocol.HookEvent{Type: protocol.HookHostPressure, Load: next})
}
