//go:build !js

package agentworker

import (
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OnChange sets the callback that hears that Status of an agent may have changed. It runs on the goroutine of the change, so it must not block.
func (h *Host) OnChange(fn func(sessionID string)) {
	h.mu.Lock()
	h.onChange = fn
	h.mu.Unlock()
}

// changed tells about a change, except while the host lets go of its workers: they go on, and the next daemon shows them.
func (h *Host) changed(sessionID string) {
	h.mu.Lock()
	fn, detached := h.onChange, h.detached
	h.mu.Unlock()
	if fn != nil && !detached {
		fn(sessionID)
	}
}

// Status describes the agent's worker; ok is false while it has none. The daemon and the start of the turn are the caller's to add.
func (h *Host) Status(sessionID string) (w protocol.AgentWorker, ok bool) {
	c := h.client(sessionID)
	if c == nil {
		return w, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	w = protocol.AgentWorker{PID: c.state.PID, Build: c.state.Build, Version: buildVersion(c.state.Build), Outdated: c.state.Build != h.build, State: c.activity.state, TurnID: c.activity.turnID}
	if !c.startedAt.IsZero() {
		at := c.startedAt
		w.StartedAt = &at
	}
	if w.State == protocol.WorkerIdle && !c.idleSince.IsZero() {
		at := c.idleSince
		w.IdleSince = &at
	}
	return w, true
}

// buildVersion is the version part of a buildID.
func buildVersion(build string) string {
	if i := strings.LastIndexByte(build, '+'); i >= 0 {
		return build[:i]
	}
	return build
}

// processStart is when the process started, zero when the system does not say.
func processStart(pid int) time.Time {
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return time.Time{}
	}
	ms, err := p.CreateTime()
	if err != nil {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

// activity is what a worker does.
type activity struct{ state, turnID string }

// activityLocked works out what the worker does now. Caller holds c.mu.
func (c *client) activityLocked() activity {
	minTurn := ""
	hasTurn := false
	for id := range c.turns {
		if !hasTurn || id < minTurn {
			minTurn = id
			hasTurn = true
		}
	}
	// Turns the agent manager has not taken up yet run all the same.
	for id := range c.unclaimed {
		if !hasTurn || id < minTurn {
			minTurn = id
			hasTurn = true
		}
	}
	switch {
	case hasTurn:
		return activity{protocol.WorkerRunning, minTurn}
	case c.background > 0 || len(c.subagents) > 0:
		return activity{state: protocol.WorkerBackground}
	}
	return activity{state: protocol.WorkerIdle}
}

// noteActivity tells about a change of what the worker does.
func (c *client) noteActivity() {
	c.mu.Lock()
	now := c.activityLocked()
	if now == c.activity {
		c.mu.Unlock()
		return
	}
	if now.state == protocol.WorkerIdle {
		c.idleSince = time.Now().UTC()
	}
	c.activity = now
	c.mu.Unlock()
	c.host.changed(c.sessionID)
}
