//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// controlCloseGrace is how long a closing daemon still sends queued events.
	controlCloseGrace   = 2 * time.Second
	controlWatchTimeout = 15 * time.Second
	controlWatchRetry   = 5 * time.Second
)

// controlOfflineAfter is how long a host may be away before it is reported, so a restart or a short network failure is not. Tests shorten it.
var controlOfflineAfter = 15 * time.Second

// controlCenter merges the events of this daemon and of its connected hosts, keeps the state they add up to, and posts them to the configured webhook. It follows the hosts without a webhook too, for control.status and because one can be set at any time.
type controlCenter struct {
	d            *Daemon
	sender       *eventhooks.Sender
	offlineAfter time.Duration
	local        *controlHost

	mu     sync.Mutex
	closed bool
	hosts  map[string]*controlHost // by connected host ID
}

// controlHost is the last known state of one daemon.
type controlHost struct {
	id, serverID, name, err string
	online                  bool
	agents                  map[string]protocol.ControlAgent
	load                    *protocol.HookLoad

	// cli is the link being watched, nil while the host is offline.
	cli   *client.Client
	epoch string
	seq   int64
	// ready is set once the watch was answered; events that overtake the answer wait in pending.
	ready   bool
	pending []protocol.ControlEvent
	// offline runs from the loss of the link until the host is reported offline.
	offline         *time.Timer
	reportedOffline bool
}

func (h *controlHost) setAgents(agents []protocol.ControlAgent) {
	h.agents = make(map[string]protocol.ControlAgent, len(agents))
	for _, a := range agents {
		h.agents[a.ID] = a
	}
}

func (h *controlHost) stopTimer() {
	if h.offline != nil {
		h.offline.Stop()
		h.offline = nil
	}
}

func newControlCenter(d *Daemon, agents []protocol.ControlAgent) *controlCenter {
	name, _ := os.Hostname()
	c := &controlCenter{
		d:            d,
		sender:       eventhooks.New(func() protocol.ControlCenterConfig { return d.cfgMgr.Config().ControlCenter }, d.logger()),
		offlineAfter: controlOfflineAfter,
		local:        &controlHost{serverID: d.cfgMgr.ServerID(), name: cmp.Or(name, "this daemon"), online: true},
		hosts:        map[string]*controlHost{},
	}
	c.local.setAgents(agents)
	return c
}

func (c *controlCenter) close() {
	c.mu.Lock()
	c.closed = true
	for _, h := range c.hosts {
		h.stopTimer()
	}
	c.mu.Unlock()
	c.sender.Close(controlCloseGrace)
}

// emitLocked records what ev says about h and sends it on.
func (c *controlCenter) emitLocked(h *controlHost, ev protocol.HookEvent) {
	switch ev.Type {
	case protocol.HookAgentState:
		if ev.State == protocol.HookStateArchived {
			delete(h.agents, ev.Agent.ID)
		} else {
			h.agents[ev.Agent.ID] = protocol.ControlAgent{HookAgent: *ev.Agent, State: ev.State}
		}
	case protocol.HookHostPressure:
		h.load = ev.Load
	}
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	// The link pinned the host's identity; what the event itself says about it does not count.
	ev.ServerID, ev.HostName = h.serverID, h.name
	c.sender.Emit(ev)
}

func (c *controlCenter) localEvent(ev protocol.HookEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.emitLocked(c.local, ev)
	}
}

// hostsChanged follows the host links: it watches a host whose link came up and starts the clock on one whose link is down.
func (c *controlCenter) hostsChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	list, err := c.d.listHosts()
	if err != nil {
		c.d.logger().Warn("control center: list hosts", "error", err)
		return
	}
	saved := make(map[string]bool, len(list))
	for _, ch := range list {
		if ch.Disabled {
			continue
		}
		saved[ch.ID] = true
		h := c.hosts[ch.ID]
		if h == nil {
			h = &controlHost{id: ch.ID, agents: map[string]protocol.ControlAgent{}}
			c.hosts[ch.ID] = h
		}
		h.name, h.serverID = ch.Name, ch.ServerID
		cli, _, err := c.d.conn.links.Client(ch.ID)
		switch {
		case err != nil:
			h.cli, h.online = nil, false
			if ch.Error != "" {
				h.err = ch.Error
			}
			if h.offline == nil && !h.reportedOffline {
				h.offline = time.AfterFunc(c.offlineAfter, func() { c.reportOffline(h) })
			}
		case cli != h.cli:
			h.stopTimer()
			h.cli, h.online, h.err, h.ready, h.pending = cli, true, "", false, nil
			if h.reportedOffline {
				h.reportedOffline = false
				c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOnline})
			}
			go c.watch(h, cli)
		}
	}
	for id, h := range c.hosts {
		if !saved[id] {
			h.stopTimer()
			h.cli = nil
			delete(c.hosts, id)
		}
	}
}

func (c *controlCenter) reportOffline(h *controlHost) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.online || h.reportedOffline || c.hosts[h.id] != h {
		return
	}
	h.offline, h.reportedOffline = nil, true
	c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostOffline, Error: h.err})
}

// watch asks the daemon behind cli for its events and brings h up to date with it.
func (c *controlCenter) watch(h *controlHost, cli *client.Client) {
	for {
		c.mu.Lock()
		if c.closed || h.cli != cli {
			c.mu.Unlock()
			return
		}
		req := protocol.ControlWatchRequest{Epoch: h.epoch, After: h.seq}
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), controlWatchTimeout)
		var res protocol.ControlWatchResponse
		err := cli.Call(ctx, protocol.MsgControlWatchReq, req, &res)
		cancel()
		if err == nil {
			c.watching(h, cli, res)
			return
		}
		old := protocol.IsUnsupportedRPCError(err)
		c.mu.Lock()
		if h.cli == cli {
			h.err = "its events cannot be read: " + err.Error()
			if old {
				h.err = "runs an older Kaji that reports no events; update it"
			}
		}
		c.mu.Unlock()
		if old {
			return
		}
		time.Sleep(controlWatchRetry)
	}
}

// watching applies the answer to a watch: the missed events when the daemon still has them all, otherwise what its state differs in. The first contact only takes the state over, as nothing is known to have changed.
func (c *controlCenter) watching(h *controlHost, cli *client.Client, res protocol.ControlWatchResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || h.cli != cli {
		return
	}
	switch {
	case h.epoch == "":
	case res.Resumed:
		for _, ce := range res.Missed {
			c.applyLocked(h, ce)
		}
	default:
		c.reconcileLocked(h, res)
	}
	h.setAgents(res.Agents)
	h.load, h.epoch, h.seq, h.err, h.ready = res.Load, res.Epoch, res.Sequence, "", true
	pending := h.pending
	h.pending = nil
	for _, ce := range pending {
		c.applyLocked(h, ce)
	}
}

func (c *controlCenter) reconcileLocked(h *controlHost, res protocol.ControlWatchResponse) {
	gone := h.agents
	h.agents = map[string]protocol.ControlAgent{}
	for _, a := range res.Agents {
		last, known := gone[a.ID]
		delete(gone, a.ID)
		if a.State == last.State {
			continue
		}
		ev := protocol.HookEvent{Type: protocol.HookAgentState, Agent: &a.HookAgent, State: a.State, PreviousState: last.State}
		c.emitLocked(h, ev)
		if known && a.State == protocol.HookStateIdle {
			ev.Type = protocol.HookAgentIdle
			c.emitLocked(h, ev)
		}
	}
	for _, a := range gone {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookAgentState, Agent: &a.HookAgent, State: protocol.HookStateArchived, PreviousState: a.State})
	}
	load := res.Load
	if load == nil {
		load = &protocol.HookLoad{Level: protocol.PressureNone}
	}
	if load.Level != loadLevel(h.load) {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Load: load})
	}
}

func loadLevel(l *protocol.HookLoad) string {
	if l == nil {
		return protocol.PressureNone
	}
	return l.Level
}

// linkEvent takes one event a connected host sent over its link.
func (c *controlCenter) linkEvent(hostID string, data json.RawMessage) {
	var ce protocol.ControlEvent
	if json.Unmarshal(data, &ce) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.hosts[hostID]
	switch {
	case c.closed || h == nil:
	case h.ready:
		c.applyLocked(h, ce)
	case len(h.pending) < eventLogSize:
		h.pending = append(h.pending, ce)
	}
}

func (c *controlCenter) applyLocked(h *controlHost, ce protocol.ControlEvent) {
	if ce.Epoch != h.epoch || ce.Sequence <= h.seq {
		return
	}
	h.seq = ce.Sequence
	ev := ce.Event
	// A host reports on its agents and its machine only; whether it is online is for the center to say.
	if agentEvent := strings.HasPrefix(ev.Type, "agent."); agentEvent && ev.Agent != nil || ev.Type == protocol.HookHostPressure && ev.Load != nil {
		c.emitLocked(h, ev)
	}
}

func (c *controlCenter) status() protocol.ControlStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	hosts := make([]*controlHost, 0, len(c.hosts))
	for _, h := range c.hosts {
		hosts = append(hosts, h)
	}
	slices.SortFunc(hosts, func(a, b *controlHost) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
	st := protocol.ControlStatus{Sequence: c.sender.Sequence()}
	for _, h := range append([]*controlHost{c.local}, hosts...) {
		out := protocol.ControlHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Error: h.err, Load: h.load, Agents: make([]protocol.ControlAgent, 0, len(h.agents))}
		for _, a := range h.agents {
			out.Agents = append(out.Agents, a)
		}
		slices.SortFunc(out.Agents, func(a, b protocol.ControlAgent) int { return cmp.Compare(a.ID, b.ID) })
		st.Hosts = append(st.Hosts, out)
	}
	return st
}

// handleControlRPC serves control.watch and control.status.
func (d *Daemon) handleControlRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgControlWatchReq:
		var req protocol.ControlWatchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, d.eventHooks.watch(client, req), nil)
	case protocol.MsgControlStatusReq:
		d.sendSessionReply(client, protocol.MsgControlStatusResp, sm.RequestID, d.control.status(), nil)
	default:
		return false
	}
	return true
}
