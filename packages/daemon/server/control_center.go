//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	controlWatchTimeout = 15 * time.Second
	controlWatchRetry   = 5 * time.Second
	// controlTick is how often the center looks whether a digest is due and whether the config changed its role.
	controlTick = 5 * time.Second
	// controlRefreshTimeout bounds how long a digest or a status waits for the hosts of idle tasks.
	controlRefreshTimeout = 5 * time.Second
)

// controlOfflineAfter is how long a host may be away before it is reported, so a restart or a short network failure is not. Tests shorten it.
var controlOfflineAfter = 15 * time.Second

var (
	errNoControlCenter  = errors.New("this daemon is not a control center; set control_center.enabled to true in its config.yaml")
	errNoControlWebhook = errors.New("the control center has no webhook; set control_center.webhook_url in its config.yaml")
)

// controlCenter merges the events of this daemon and of its connected hosts, keeps the state they add up to and the register of tasks (control_tasks.go), and posts to the configured webhook. It only reads from the hosts, and changes nothing about where work goes. While the role is off it follows this daemon only, which costs nothing and sends nothing.
type controlCenter struct {
	d            *Daemon
	sender       *eventhooks.Sender
	offlineAfter time.Duration
	local        *controlHost
	stopped      context.Context
	stop         context.CancelFunc

	// mu is taken after the locks of eventHooks.
	mu     sync.Mutex
	closed bool
	// enabled is the role as the hosts were last followed with.
	enabled        bool
	hosts          map[string]*controlHost // by connected host ID
	hostByServerID map[string]*controlHost // reverse index: serverID -> *controlHost
	tasks          map[string]store.ControlTask
	taskBySession  map[[2]string]string // reverse index: [serverID, sessionID] -> task key
	taskOrder      []string             // cached task keys sorted by (RegisteredAt, Key)
	taskOrderValid bool
	taskOrderCount int
	// keys serializes what is done to one task; a lock is a full channel.
	keys map[string]chan struct{}
	// nextDigest is zero while no digest is due.
	nextDigest time.Time
}

// controlHost is the last known state of one daemon.
type controlHost struct {
	id, serverID, name, err string
	online                  bool
	sessions                map[string]protocol.ControlSession
	load                    *protocol.HookHost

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

func (h *controlHost) setSessions(sessions []protocol.ControlSession) {
	h.sessions = make(map[string]protocol.ControlSession, len(sessions))
	for _, s := range sessions {
		h.sessions[s.ID] = s
	}
}

func (h *controlHost) stopTimer() {
	if h.offline != nil {
		h.offline.Stop()
		h.offline = nil
	}
}

func newControlCenter(d *Daemon, sessions []protocol.ControlSession) *controlCenter {
	name, _ := os.Hostname()
	serverID := d.cfgMgr.ServerID()
	c := &controlCenter{
		d:              d,
		sender:         eventhooks.New(serverID, func() protocol.EventWebhookConfig { return d.cfgMgr.Config().ControlCenter.Webhook() }, d.logger()),
		offlineAfter:   controlOfflineAfter,
		local:          &controlHost{serverID: serverID, name: cmp.Or(name, "this daemon"), online: true},
		hosts:          map[string]*controlHost{},
		hostByServerID: map[string]*controlHost{},
		tasks:          map[string]store.ControlTask{},
		taskBySession:  map[[2]string]string{},
		keys:           map[string]chan struct{}{},
	}
	c.stopped, c.stop = context.WithCancel(context.Background())
	tasks, err := d.store.ListControlTasks()
	if err != nil {
		d.logger().Error("control center: read tasks", "error", err)
	}
	for _, t := range tasks {
		c.setTaskLocked(t)
	}
	c.local.setSessions(sessions)
	c.syncTasksLocked(c.local)
	return c
}

// start follows the hosts and sends the digests until close.
func (c *controlCenter) start() {
	c.hostsChanged()
	go func() {
		t := time.NewTicker(controlTick)
		defer t.Stop()
		for {
			select {
			case <-c.stopped.Done():
				return
			case now := <-t.C:
				c.d.pages.sync()
				c.tick(now)
			}
		}
	}()
}

func (c *controlCenter) close() {
	c.stop()
	c.mu.Lock()
	c.closed = true
	for _, h := range c.hosts {
		h.stopTimer()
	}
	c.mu.Unlock()
	c.sender.Close(eventHookCloseGrace)
}

func (c *controlCenter) config() protocol.ControlCenterConfig {
	return c.d.cfgMgr.Config().ControlCenter
}

// tick takes up a changed role and sends the digest when it is due. The first one goes out a whole interval after the center started or got its webhook.
func (c *controlCenter) tick(now time.Time) {
	cfg := c.config()
	c.mu.Lock()
	changed := cfg.Enabled != c.enabled
	c.mu.Unlock()
	if changed {
		c.hostsChanged()
	}
	// The config was validated when it was read.
	interval, _ := cfg.Digest()
	c.mu.Lock()
	due := false
	switch latest := now.Add(interval); {
	case interval == 0 || cfg.Webhook().URL == "":
		c.nextDigest = time.Time{}
	case c.nextDigest.IsZero() || c.nextDigest.After(latest):
		c.nextDigest = latest
	case !now.Before(c.nextDigest):
		due, c.nextDigest = true, latest
	}
	c.mu.Unlock()
	if due {
		c.sendDigest(c.stopped)
	}
}

// sendDigest builds the digest and queues it for the webhook.
func (c *controlCenter) sendDigest(ctx context.Context) protocol.ControlDigest {
	digest := c.digest(ctx)
	c.sender.Emit(protocol.HookEvent{Type: protocol.HookControlDigest, HostName: c.local.name, Digest: &digest})
	return digest
}

// emitLocked records what ev says about h and sends it on.
func (c *controlCenter) emitLocked(h *controlHost, ev protocol.HookEvent) {
	if ev.ID == "" {
		ev.ID, ev.Time = uuid.NewString(), time.Now().UTC()
	}
	// The link pinned the host's identity; what the event itself says about it does not count.
	ev.ServerID, ev.HostName, ev.TaskKey = h.serverID, h.name, ""
	if ev.Session != nil {
		ev.TaskKey = c.taskOfLocked(h.serverID, ev.Session.ID)
	}
	switch ev.Type {
	case protocol.HookSessionState:
		if ev.State == protocol.HookStateArchived {
			delete(h.sessions, ev.Session.ID)
		} else {
			h.sessions[ev.Session.ID] = protocol.ControlSession{HookSession: *ev.Session, State: ev.State}
		}
		if ev.TaskKey != "" {
			c.setTaskStateLocked(ev.TaskKey, ev.State)
		}
	case protocol.HookHostPressure:
		h.load = ev.Host
	}
	c.sender.Emit(ev)
	if ev.Type == protocol.HookSessionState && ev.State == protocol.HookStateNeedsInput {
		ev.Type, ev.ID = protocol.HookSessionQuestion, uuid.NewString()
		c.sender.Emit(ev)
	}
}

func (c *controlCenter) localEvent(ev protocol.HookEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.emitLocked(c.local, ev)
	}
}

// hostsChanged follows the host links: it watches a host whose link came up and starts the clock on one whose link is down. Without the role it lets go of all of them.
func (c *controlCenter) hostsChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.enabled = c.config().Enabled
	var list []protocol.ConnectedHost
	if c.enabled {
		var err error
		if list, err = c.d.listHosts(); err != nil {
			c.d.logger().Warn("control center: list hosts", "error", err)
			return
		}
	}
	// The same daemon may be saved under several addresses; the one that is connected counts.
	slices.SortStableFunc(list, func(a, b protocol.ConnectedHost) int {
		return cmp.Compare(offlineRank(a), offlineRank(b))
	})
	seen := map[string]bool{c.local.serverID: true}
	followed := make(map[string]bool, len(list))
	for _, ch := range list {
		if ch.Disabled || ch.ServerID != "" && seen[ch.ServerID] {
			continue
		}
		seen[ch.ServerID], followed[ch.ID] = true, true
		h := c.hosts[ch.ID]
		if h == nil {
			h = &controlHost{id: ch.ID, sessions: map[string]protocol.ControlSession{}}
			c.hosts[ch.ID] = h
		}
		h.name, h.serverID = cmp.Or(ch.Name, ch.ID), ch.ServerID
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
		if !followed[id] {
			h.stopTimer()
			h.cli = nil
			delete(c.hosts, id)
		}
	}
	c.rebuildHostServerIndexLocked()
}

func offlineRank(h protocol.ConnectedHost) int {
	if h.Status == "online" {
		return 0
	}
	return 1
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
		ctx, cancel := context.WithTimeout(c.stopped, controlWatchTimeout)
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
		select {
		case <-c.stopped.Done():
			return
		case <-time.After(controlWatchRetry):
		}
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
	h.setSessions(res.Sessions)
	c.syncTasksLocked(h)
	h.load, h.epoch, h.seq, h.err, h.ready = res.Load, res.Epoch, res.Sequence, "", true
	pending := h.pending
	h.pending = nil
	for _, ce := range pending {
		c.applyLocked(h, ce)
	}
}

func (c *controlCenter) reconcileLocked(h *controlHost, res protocol.ControlWatchResponse) {
	gone := h.sessions
	h.sessions = map[string]protocol.ControlSession{}
	for _, s := range res.Sessions {
		last, known := gone[s.ID]
		delete(gone, s.ID)
		if s.State == last.State {
			continue
		}
		ev := protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: s.State, PreviousState: last.State}
		c.emitLocked(h, ev)
		if known && s.State == protocol.HookStateIdle {
			ev.Type = protocol.HookSessionIdle
			c.emitLocked(h, ev)
		}
	}
	for _, s := range gone {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookSessionState, Session: &s.HookSession, State: protocol.HookStateArchived, PreviousState: s.State})
	}
	load := res.Load
	if load == nil {
		load = &protocol.HookHost{Level: protocol.PressureNone}
	}
	if load.Level != loadLevel(h.load) {
		c.emitLocked(h, protocol.HookEvent{Type: protocol.HookHostPressure, Host: load})
	}
}

func loadLevel(l *protocol.HookHost) string {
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
	// A host reports on its sessions and its machine only; whether it is online, and what waits for an answer, is for the center to say.
	if !slices.Contains(protocol.EventWebhookTypes, ev.Type) {
		return
	}
	if strings.HasPrefix(ev.Type, "session.") && ev.Session != nil || ev.Type == protocol.HookHostPressure && ev.Host != nil {
		c.emitLocked(h, ev)
	}
}

// hostsLocked lists this daemon first and then the others by name.
func (c *controlCenter) hostsLocked() []*controlHost {
	hosts := slices.SortedFunc(maps.Values(c.hosts), func(a, b *controlHost) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) })
	return append([]*controlHost{c.local}, hosts...)
}

func (c *controlCenter) status(ctx context.Context) protocol.ControlStatus {
	c.refreshTasks(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	st := protocol.ControlStatus{Sequence: c.sender.Sequence(), Webhook: c.config().Webhook().URL != "", Tasks: c.taskListLocked()}
	if next := c.nextDigest; !next.IsZero() {
		next = next.UTC()
		st.NextDigest = &next
	}
	for _, h := range c.hostsLocked() {
		out := protocol.ControlHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Error: h.err, Load: h.load}
		out.Sessions = slices.AppendSeq(make([]protocol.ControlSession, 0, len(h.sessions)), maps.Values(h.sessions))
		slices.SortFunc(out.Sessions, func(a, b protocol.ControlSession) int { return cmp.Compare(a.ID, b.ID) })
		st.Hosts = append(st.Hosts, out)
	}
	return st
}

func (c *controlCenter) digest(ctx context.Context) protocol.ControlDigest {
	c.refreshTasks(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	out := protocol.ControlDigest{Tasks: c.taskListLocked()}
	for _, h := range c.hostsLocked() {
		sum := protocol.ControlDigestHost{HostID: h.id, ServerID: h.serverID, Name: h.name, Online: h.online, Error: h.err, Load: h.load, Sessions: map[string]int{}}
		for _, s := range h.sessions {
			sum.Sessions[s.State]++
		}
		out.Hosts = append(out.Hosts, sum)
	}
	return out
}

// handleControlRPC serves control.*. Every daemon can be watched and has pages; the rest needs the role.
func (d *Daemon) handleControlRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	center := func() error {
		if !d.control.config().Enabled {
			return errNoControlCenter
		}
		return nil
	}
	switch sm.Type {
	case protocol.MsgControlWatchReq:
		var req protocol.ControlWatchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgControlWatchResp, sm.RequestID, d.eventHooks.watch(client, req), nil)
	case protocol.MsgControlStatusReq:
		var res protocol.ControlStatus
		err := center()
		if err == nil {
			res = d.control.status(ctx)
		}
		d.sendSessionReply(client, protocol.MsgControlStatusResp, sm.RequestID, res, err)
	case protocol.MsgControlTaskRegisterReq:
		var req protocol.ControlTaskRegisterRequest
		var res protocol.ControlTaskRegisterResponse
		err := cmp.Or(center(), json.Unmarshal(sm.Data, &req))
		if err == nil {
			res, err = d.control.register(ctx, client, req)
		}
		d.sendSessionReply(client, protocol.MsgControlTaskRegisterResp, sm.RequestID, res, err)
	case protocol.MsgControlDigestReq:
		var req protocol.ControlDigestRequest
		var res protocol.ControlDigest
		err := cmp.Or(center(), json.Unmarshal(sm.Data, &req))
		switch {
		case err != nil:
		case !req.Send:
			res = d.control.digest(ctx)
		case !client.permissions().has(protocol.PermDaemonManage):
			err = errors.New("sending the digest needs the daemon.manage permission")
		case d.control.config().Webhook().URL == "":
			err = errNoControlWebhook
		default:
			res = d.control.sendDigest(ctx)
		}
		d.sendSessionReply(client, protocol.MsgControlDigestResp, sm.RequestID, res, err)
	case protocol.MsgControlPagesReq:
		d.sendSessionReply(client, protocol.MsgControlPagesResp, sm.RequestID, d.controlPages(ctx), nil)
	case protocol.MsgControlLinkCreateReq:
		var req protocol.CreateControlLinkRequest
		var res protocol.CreateControlLinkResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			client.mu.Lock()
			issuer := client.principalID
			client.mu.Unlock()
			res, err = d.createControlLink(ctx, client.permissions(), issuer, req)
		}
		d.sendSessionReply(client, protocol.MsgControlLinkCreateResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
