//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/daemon/nettunnel"
	"github.com/yldm-ai/kaji/packages/daemon/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// connectedHostsState groups the daemon's connection-level subsystems: the connected-clients notifier, persistent host links with routed sessions, and the TCP network tunnel.
type connectedHostsState struct {
	links   *hub.LinkManager
	fleet   *hub.Fleet
	net     *nettunnel.Service
	tailnet *tailnet.Node

	placer     *placement.Placer
	stopPlacer context.CancelFunc
	// lastPlaced is the last decision of placeKeyed.
	lastPlaced atomic.Pointer[protocol.PlacementDecision]

	notifyMu    sync.Mutex
	notifyTimer *time.Timer

	routesMu sync.Mutex
	routes   map[string]*hostRoute
}

type hostRoute struct {
	id        string
	hostID    string
	owner     *wsClient
	transport relay.Transport
	ctx       context.Context
	cancel    context.CancelFunc
	// credential is what this daemon presents to the host, for the hello of a session that brings none.
	credential string
	// out carries owner frames to the destination in arrival order; one writer goroutine drains it.
	out chan protocol.HostRouteFrame
}

// routeOutboundFrames bounds the frames buffered per route before the owner's read loop waits for the destination.
const routeOutboundFrames = 256

var tailscaleV4 = netip.MustParsePrefix("100.64.0.0/10")
var tailscaleV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// directClientMeta classifies a direct WebSocket peer as local (loopback), tailscale (CGNAT / Tailscale ULA), or direct.
func directClientMeta(remoteAddr string) connMeta {
	meta := connMeta{transport: protocol.SessionTransportDirect, remoteAddr: remoteAddr}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return meta
	}
	addr = addr.Unmap()
	switch {
	case addr.IsLoopback():
		meta.transport = protocol.SessionTransportLocal
	case tailscaleV4.Contains(addr) || tailscaleV6.Contains(addr):
		meta.transport = protocol.SessionTransportTailscale
	}
	return meta
}

func (d *Daemon) startConnectedHosts() {
	d.conn = &connectedHostsState{
		net:    nettunnel.NewService(nettunnel.Options{}),
		routes: make(map[string]*hostRoute),
	}
	d.conn.links = hub.NewLinkManager(d.store, d.cfgMgr.ServerID(), func() {
		d.broadcastHostsChanged()
		d.mirrorHostsChanged()
		d.control.hostsChanged()
		d.tasks.hostsChanged()
		d.conn.fleet.Wake()
	})
	d.conn.fleet = d.newFleet()
	d.startMirrors()
	d.conn.links.Sync()
	d.conn.fleet.Start()
	d.control.start()
	d.tasks.hostsChanged()
	d.tasks.start()
	d.mcp.SetRemoteHosts(mcpRemoteHosts{d: d})
	d.sessions.SetBranchFetcher(d.fetchSwarmBranch)
	d.mcp.SetPlacer(func(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		req.CreatedBy = protocol.ProvenanceMCPSession
		return d.placeWorkspace(ctx, nil, req)
	})
	d.sessions.SetRemoteSessions(mcpRemoteHosts{d: d})
	d.mcp.ResumeSwarms()
	d.tunnels.OnChange(func(e protocol.TunnelExposure) {
		d.broadcastSessionEvent(protocol.MsgTunnelExposureChanged, e)
	})
	if !d.opts.StudioPractice {
		// Never serve the daemon's ordinary HTTP mux or passwordless WebSocket over the private network. The control pages ask everyone on it for a token.
		mux := http.NewServeMux()
		mux.Handle("/", d.pages.tailnetHandler())
		mux.HandleFunc("/relay/ws", func(w http.ResponseWriter, r *http.Request) {
			d.handleNoiseWS(w, r, connMeta{transport: protocol.SessionTransportTailscale, remoteAddr: r.RemoteAddr})
		})
		node := tailnet.New(filepath.Join(d.cfgMgr.HomeDir(), "tailnet"), "kaji-host", mux)
		d.conn.tailnet = node
		go func() {
			if err := node.Resume(); err != nil {
				d.logger().Warn("resume Tailscale", "error", err)
			}
		}()
	}
}

// mcpRemoteHosts adapts host links to the MCP orchestration tools.
type mcpRemoteHosts struct{ d *Daemon }

func (m mcpRemoteHosts) ListHosts() ([]protocol.ConnectedHost, error) { return m.d.listHosts() }
func (m mcpRemoteHosts) IsLocal(serverID string) bool                 { return m.d.conn.links.IsLocal(serverID) }
func (m mcpRemoteHosts) Call(ctx context.Context, serverID, msgType string, req, out any) error {
	return m.d.conn.links.Call(ctx, serverID, msgType, req, out)
}
func (m mcpRemoteHosts) ImportProject(ctx context.Context, serverID, remoteURL string) (string, error) {
	res, err := m.d.importProjectOn(ctx, serverID, remoteURL)
	return res.Project.ID, err
}

func (d *Daemon) stopConnectedHosts() {
	if d.conn == nil {
		return
	}
	if d.conn.stopPlacer != nil {
		d.conn.stopPlacer()
	}
	if d.conn.tailnet != nil {
		d.conn.tailnet.Close()
	}
	d.mcp.Close()
	d.conn.fleet.Close()
	d.conn.links.Close()
	d.conn.net.Close()
	d.conn.notifyMu.Lock()
	if d.conn.notifyTimer != nil {
		d.conn.notifyTimer.Stop()
	}
	d.conn.notifyMu.Unlock()
}

// sendEvent pushes one session event to a single client.
func (d *Daemon) sendEvent(c *wsClient, eventType string, data any) {
	envBytes, err := marshalSessionEvent(eventType, data)
	if err != nil {
		return
	}
	c.enqueue(websocket.MessageText, envBytes)
}

// --- Connected clients ---

func (c *wsClient) internal() bool {
	return c.clientType == protocol.ClientCLI || c.clientType == protocol.ClientMCP
}

func (c *wsClient) summary(current *wsClient) protocol.ConnectedClient {
	c.mu.Lock()
	defer c.mu.Unlock()
	cc := protocol.ConnectedClient{
		SessionID:        c.id,
		ClientID:         c.clientID,
		ClientType:       c.clientType,
		AppVersion:       c.appVersion,
		PrincipalID:      c.principalID,
		PrincipalName:    c.principalName,
		Transport:        c.meta.transport,
		RemoteAddr:       c.meta.remoteAddr,
		Permissions:      c.perms.list(),
		ConnectedAt:      c.connectedAt,
		IsCurrentSession: c == current,
	}
	if c.meta.clientInfo != nil {
		cc.Name = strings.TrimSpace(c.meta.clientInfo.Name)
		cc.Platform = c.meta.clientInfo.Platform
	}
	cc.ViaHostLink = cc.ClientType == protocol.ClientCLI && cc.Name == "Kaji host link"
	return cc
}

// connectedClientsSnapshot lists authenticated sessions ordered current first, then oldest first. CLI and MCP sessions are hidden unless includeInternal, except the current session and host links.
func (d *Daemon) connectedClientsSnapshot(current *wsClient, includeInternal bool) protocol.ConnectedClientsSnapshot {
	list := d.clientsSnapshot()
	out := protocol.ConnectedClientsSnapshot{Sessions: make([]protocol.ConnectedClient, 0, len(list))}
	for _, c := range list {
		if !c.isAuthenticated() {
			continue
		}
		s := c.summary(current)
		if (s.ClientType == protocol.ClientCLI || s.ClientType == protocol.ClientMCP) && !includeInternal && !s.IsCurrentSession && !s.ViaHostLink {
			continue
		}
		out.Sessions = append(out.Sessions, s)
	}
	sort.Slice(out.Sessions, func(i, j int) bool {
		a, b := out.Sessions[i], out.Sessions[j]
		if a.IsCurrentSession != b.IsCurrentSession {
			return a.IsCurrentSession
		}
		return a.ConnectedAt.Before(b.ConnectedAt)
	})
	return out
}

// notifyClientsChanged pushes daemon.clients.changed (debounced 100ms) to every observing client, each with its own current-session flag.
func (d *Daemon) notifyClientsChanged() {
	if d.conn == nil {
		return
	}
	d.conn.notifyMu.Lock()
	defer d.conn.notifyMu.Unlock()
	if d.conn.notifyTimer != nil {
		return
	}
	d.conn.notifyTimer = time.AfterFunc(100*time.Millisecond, func() {
		d.conn.notifyMu.Lock()
		d.conn.notifyTimer = nil
		d.conn.notifyMu.Unlock()
		d.flushClientsChanged()
	})
}

type flushObserver struct {
	client          *wsClient
	includeInternal bool
	entryIdx        int
}

type flushBaseEntry struct {
	client   *wsClient
	summary  protocol.ConnectedClient
	perms    sessionPermissions
	internal bool
	obsIdx   int
}

type flushRawSpan struct {
	allStart int
	allEnd   int
	pubStart int // -1 if excluded from public (non-internal) view
	pubEnd   int
	boolOff  int // offset of "false" relative to allStart, or -1 if fallback
}

type clientsFlushScratch struct {
	observers []flushObserver
	entries   []flushBaseEntry
	spans     []flushRawSpan
	allArena  []byte
	pubArena  []byte
}

var clientsFlushPool = sync.Pool{
	New: func() any {
		return &clientsFlushScratch{
			allArena: make([]byte, 0, 8192),
			pubArena: make([]byte, 0, 8192),
		}
	},
}

// flushClientsChanged computes the sorted authenticated session list once and projects per-observer snapshots without O(M*N) locking or sorting.
func (d *Daemon) flushClientsChanged() {
	list := d.clientsSnapshot()
	if len(list) == 0 {
		return
	}

	sc := clientsFlushPool.Get().(*clientsFlushScratch)
	observers := sc.observers[:0]
	entries := sc.entries[:0]
	hasHiddenInternal := false

	// Single lock per client collects both observer subscriptions and authenticated client summaries
	// without allocating per-client []protocol.DaemonPermission slices.
	for _, c := range list {
		c.mu.Lock()
		observe := c.clientsSub
		includeInternal := c.clientsSubAll
		authed := c.authenticated
		if !authed && !observe {
			c.mu.Unlock()
			continue
		}
		obsIdx := -1
		if observe {
			obsIdx = len(observers)
			observers = append(observers, flushObserver{
				client:          c,
				includeInternal: includeInternal,
				entryIdx:        -1,
			})
		}
		if authed {
			cc := protocol.ConnectedClient{
				SessionID:     c.id,
				ClientID:      c.clientID,
				ClientType:    c.clientType,
				AppVersion:    c.appVersion,
				PrincipalID:   c.principalID,
				PrincipalName: c.principalName,
				Transport:     c.meta.transport,
				RemoteAddr:    c.meta.remoteAddr,
				ConnectedAt:   c.connectedAt,
			}
			if c.meta.clientInfo != nil {
				cc.Name = strings.TrimSpace(c.meta.clientInfo.Name)
				cc.Platform = c.meta.clientInfo.Platform
			}
			cc.ViaHostLink = cc.ClientType == protocol.ClientCLI && cc.Name == "Kaji host link"
			internal := cc.ClientType == protocol.ClientCLI || cc.ClientType == protocol.ClientMCP
			if internal && !cc.ViaHostLink {
				hasHiddenInternal = true
			}
			entries = append(entries, flushBaseEntry{
				client:   c,
				summary:  cc,
				perms:    c.perms,
				internal: internal,
				obsIdx:   obsIdx,
			})
		}
		c.mu.Unlock()
	}

	defer func() {
		clear(observers)
		clear(entries)
		sc.observers = observers[:0]
		sc.entries = entries[:0]
		if cap(sc.allArena) > 512<<10 {
			sc.allArena = nil
		}
		if cap(sc.pubArena) > 512<<10 {
			sc.pubArena = nil
		}
		clientsFlushPool.Put(sc)
	}()

	if len(observers) == 0 {
		return
	}

	slices.SortFunc(entries, func(a, b flushBaseEntry) int {
		return a.summary.ConnectedAt.Compare(b.summary.ConnectedAt)
	})
	for i := range entries {
		if oi := entries[i].obsIdx; oi >= 0 {
			observers[oi].entryIdx = i
		}
	}

	// Pre-marshal each ConnectedClient once into contiguous comma-separated arenas
	// so every observer frame assembles in 2 bulk byte copies instead of O(N) appends.
	allArena := sc.allArena[:0]
	pubArena := sc.pubArena[:0]
	spans := sc.spans
	if cap(spans) < len(entries) {
		spans = make([]flushRawSpan, len(entries))
	} else {
		spans = spans[:len(entries)]
	}
	var fallbackCurrent [][]byte
	for i := range entries {
		if len(allArena) > 0 {
			allArena = append(allArena, ',')
		}
		start := len(allArena)
		var bOff int
		if next, absOff, ok := appendConnectedClientSplitJSONWithPerms(allArena, &entries[i].summary, entries[i].perms); ok {
			allArena = next
			bOff = absOff - start
		} else {
			s := entries[i].summary
			s.Permissions = entries[i].perms.list()
			raw, _ := json.Marshal(s)
			allArena = append(allArena, raw...)
			bOff = -1
		}
		end := len(allArena)
		sp := flushRawSpan{
			allStart: start,
			allEnd:   end,
			pubStart: start,
			pubEnd:   end,
			boolOff:  bOff,
		}
		if hasHiddenInternal {
			if entries[i].internal && !entries[i].summary.ViaHostLink {
				sp.pubStart = -1
				sp.pubEnd = -1
			} else {
				if len(pubArena) > 0 {
					pubArena = append(pubArena, ',')
				}
				sp.pubStart = len(pubArena)
				pubArena = append(pubArena, allArena[start:end]...)
				sp.pubEnd = len(pubArena)
			}
		}
		spans[i] = sp
	}
	sc.allArena = allArena
	sc.pubArena = pubArena
	sc.spans = spans

	const framePrefix = `{"type":"session","payload":{"type":"` + protocol.MsgDaemonClientsChanged + `","data":{"sessions":[`
	const frameSuffix = `]}}}`

	for _, obs := range observers {
		curIdx := obs.entryIdx
		hasCur := curIdx >= 0
		var curFallback []byte
		if hasCur && spans[curIdx].boolOff < 0 {
			if fallbackCurrent == nil {
				fallbackCurrent = make([][]byte, len(entries))
			}
			if fallbackCurrent[curIdx] == nil {
				s := entries[curIdx].summary
				s.Permissions = entries[curIdx].perms.list()
				s.IsCurrentSession = true
				fallbackCurrent[curIdx], _ = json.Marshal(s)
			}
			curFallback = fallbackCurrent[curIdx]
		}

		useAll := obs.includeInternal || !hasHiddenInternal
		viewBuf := allArena
		if !useAll {
			viewBuf = pubArena
		}

		if !hasCur {
			buf := make([]byte, 0, len(framePrefix)+len(viewBuf)+len(frameSuffix))
			buf = append(buf, framePrefix...)
			buf = append(buf, viewBuf...)
			buf = append(buf, frameSuffix...)
			obs.client.enqueue(websocket.MessageText, buf)
			continue
		}

		sp := spans[curIdx]
		curLen := sp.allEnd - sp.allStart - 1 // "false" -> "true" is 1 byte shorter
		if sp.boolOff < 0 {
			curLen = len(curFallback)
		}
		vStart, vEnd := sp.allStart, sp.allEnd
		if !useAll {
			vStart, vEnd = sp.pubStart, sp.pubEnd
		}

		var restLen int
		if vStart >= 0 {
			restLen = len(viewBuf) - (vEnd - vStart)
		} else if len(viewBuf) > 0 {
			restLen = 1 + len(viewBuf)
		}
		buf := make([]byte, 0, len(framePrefix)+curLen+restLen+len(frameSuffix))
		buf = append(buf, framePrefix...)
		if sp.boolOff >= 0 {
			absBool := sp.allStart + sp.boolOff
			buf = append(buf, allArena[sp.allStart:absBool]...)
			buf = append(buf, "true"...)
			buf = append(buf, allArena[absBool+len("false"):sp.allEnd]...)
		} else {
			buf = append(buf, curFallback...)
		}
		if vStart >= 0 {
			if vStart > 0 {
				buf = append(buf, ',')
				buf = append(buf, viewBuf[:vStart-1]...)
			}
			if vEnd < len(viewBuf) {
				buf = append(buf, viewBuf[vEnd:]...)
			}
		} else if len(viewBuf) > 0 {
			buf = append(buf, ',')
			buf = append(buf, viewBuf...)
		}
		buf = append(buf, frameSuffix...)
		obs.client.enqueue(websocket.MessageText, buf)
	}
}

func (d *Daemon) disconnectClients(current *wsClient, req protocol.DisconnectClientRequest) (int, error) {
	if req.SessionID == "" && req.ClientID == "" {
		return 0, errors.New("sessionId or clientId is required")
	}
	d.mu.RLock()
	var targets []*wsClient
	for _, c := range d.clients {
		c.mu.Lock()
		match := (req.SessionID != "" && c.id == req.SessionID) || (req.ClientID != "" && c.clientID == req.ClientID)
		c.mu.Unlock()
		if match {
			targets = append(targets, c)
		}
	}
	d.mu.RUnlock()
	for _, c := range targets {
		if c == current {
			return 0, errors.New("cannot disconnect the current session")
		}
	}
	if len(targets) == 0 {
		return 0, errors.New("session not found")
	}
	for _, c := range targets {
		// Tunnels opened with this session's tickets go with it.
		d.conn.net.RevokeOwner(c.id)
		_ = c.transport.Close(websocket.StatusPolicyViolation, "disconnected by host")
	}
	return len(targets), nil
}

// --- Hosts ---

func (d *Daemon) listHosts() ([]protocol.ConnectedHost, error) {
	list, err := d.hub.ListHosts()
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []protocol.ConnectedHost{}
	}
	return d.conn.links.Overlay(list), nil
}

// hostsFor is list as a session with perms may see it. How this daemon signs in to its hosts is only for sessions with daemon.manage, which routed sessions, the other way to act with it, need too.
func hostsFor(perms sessionPermissions, list []protocol.ConnectedHost) []protocol.ConnectedHost {
	if perms.has(protocol.PermDaemonManage) {
		return list
	}
	out := slices.Clone(list)
	for i := range out {
		h := &out[i]
		h.AuthToken, h.URL = "", protocol.URLWithoutPassword(anytls.Redact(h.URL))
		// The query of a WebSocket address can hold a token of the proxy in front of the host.
		if at := strings.IndexByte(h.URL, '?'); at >= 0 && strings.HasPrefix(h.URL, "ws") {
			h.Error = strings.ReplaceAll(h.Error, h.URL[at:], "")
			h.Name = strings.ReplaceAll(h.Name, h.URL[at:], "")
			h.URL = h.URL[:at]
		}
	}
	return out
}

func (d *Daemon) sendHost(client *wsClient, respType, reqID string, h protocol.ConnectedHost, err error) {
	d.sendSessionReply(client, respType, reqID, hostsFor(client.permissions(), []protocol.ConnectedHost{h})[0], err)
}

func (d *Daemon) sendHosts(client *wsClient, respType, reqID string, list []protocol.ConnectedHost, err error) {
	d.sendSessionReply(client, respType, reqID, hostsFor(client.permissions(), list), err)
}

func (d *Daemon) broadcastHostsChanged() {
	list, err := d.listHosts()
	if err != nil {
		return
	}
	for _, c := range d.clientsSnapshot() {
		if perms := c.permissions(); perms.allowsOutbound(protocol.MsgHubHostsChanged) {
			_ = d.sendSessionEvent(c, protocol.MsgHubHostsChanged, hostsFor(perms, list))
		}
	}
}

// --- Routed sessions ---

func (d *Daemon) openRoute(ctx context.Context, owner *wsClient, req protocol.HostRouteOpenRequest) (protocol.HostRouteOpenResponse, error) {
	h, ok := d.conn.links.Resolve(req.HostID)
	if !ok {
		return protocol.HostRouteOpenResponse{}, fmt.Errorf("connected host %q not found", req.HostID)
	}
	if h.Disabled {
		return protocol.HostRouteOpenResponse{}, fmt.Errorf("connected host %q is disabled", h.Name)
	}
	// Routes only go to hosts whose persistent link is online, i.e. whose serverId passed the pinning, self and duplicate checks.
	if _, _, err := d.conn.links.Client(h.ID); err != nil {
		return protocol.HostRouteOpenResponse{}, err
	}
	owner.mu.Lock()
	viaLink := owner.meta.clientInfo != nil && owner.meta.clientInfo.Name == "Kaji host link"
	owner.mu.Unlock()
	if viaLink {
		// A routed session cannot select a second hop.
		return protocol.HostRouteOpenResponse{}, errors.New("routes cannot be opened from a host link")
	}
	dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
	transport, err := hub.DialHostTransport(dctx, h)
	dcancel()
	if err != nil {
		return protocol.HostRouteOpenResponse{}, err
	}
	rctx, cancel := context.WithCancel(context.Background())
	rt := &hostRoute{id: "route-" + uuid.NewString()[:12], hostID: h.ID, owner: owner, transport: transport, ctx: rctx, cancel: cancel, credential: h.AuthToken, out: make(chan protocol.HostRouteFrame, routeOutboundFrames)}
	d.conn.routesMu.Lock()
	d.conn.routes[rt.id] = rt
	d.conn.routesMu.Unlock()
	owner.mu.Lock()
	gone := owner.closed
	owner.mu.Unlock()
	if gone {
		// Its routes were closed before this one was there.
		d.closeClientRoutes(owner)
		return protocol.HostRouteOpenResponse{}, errors.New("the client disconnected")
	}
	go d.pumpRoute(rctx, rt)
	go d.writeRoute(rt)
	return protocol.HostRouteOpenResponse{RouteID: rt.id, HostID: h.ID, ServerID: h.ServerID}, nil
}

func (d *Daemon) pumpRoute(ctx context.Context, rt *hostRoute) {
	reason := "route closed"
	defer func() {
		d.conn.routesMu.Lock()
		_, live := d.conn.routes[rt.id]
		delete(d.conn.routes, rt.id)
		d.conn.routesMu.Unlock()
		// Releases writeRoute, and the owner's read loop when it waits for room in the queue.
		rt.cancel()
		_ = rt.transport.Close(websocket.StatusNormalClosure, "route closed")
		if live {
			d.sendEvent(rt.owner, protocol.MsgHubRouteClosed, protocol.HostRouteCloseRequest{RouteID: rt.id, Reason: reason})
		}
	}()
	for {
		// A host that sends faster than the owner takes it, as a busy terminal does, waits here. A full send queue would end the owner's connection to every computer.
		for rt.owner.bufBytes.Load() >= protocol.MaxOutboundBufferBytes/2 || len(rt.owner.sendCh) >= canvasSendBacklog {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		mt, data, err := rt.transport.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				reason = err.Error()
			}
			return
		}
		frame := protocol.HostRouteFrame{RouteID: rt.id}
		if mt == websocket.MessageBinary {
			frame.IsBin = true
			frame.Binary = data
		} else {
			frame.Text = string(data)
		}
		d.sendEvent(rt.owner, protocol.MsgHubRouteFrame, frame)
	}
}

func (d *Daemon) routeFor(owner *wsClient, routeID string) (*hostRoute, error) {
	d.conn.routesMu.Lock()
	rt := d.conn.routes[routeID]
	d.conn.routesMu.Unlock()
	if rt == nil || rt.owner != owner {
		return nil, fmt.Errorf("route %q not found", routeID)
	}
	return rt, nil
}

// enqueueRouteFrame queues one owner frame for its route. The owner's read loop calls it directly (not on a per-message goroutine) so frames reach the destination in the order they were sent; it waits while the route's buffer is full.
func (d *Daemon) enqueueRouteFrame(owner *wsClient, sm protocol.SessionMessage) {
	var f protocol.HostRouteFrame
	if err := json.Unmarshal(sm.Data, &f); err != nil {
		return
	}
	rt, err := d.routeFor(owner, f.RouteID)
	if err != nil {
		d.sendEvent(owner, protocol.MsgHubRouteClosed, protocol.HostRouteCloseRequest{RouteID: f.RouteID, Reason: err.Error()})
		return
	}
	select {
	case rt.out <- f:
	case <-rt.ctx.Done():
	}
}

// writeRoute drains a route's outbound queue in order; a failed write closes the transport, which ends pumpRoute and reports hub.route.closed.
func (d *Daemon) writeRoute(rt *hostRoute) {
	hello := true
	for {
		select {
		case <-rt.ctx.Done():
			return
		case f := <-rt.out:
			if hello && !f.IsBin {
				f.Text = withLinkCredential(f.Text, rt.credential)
			}
			hello = false
			wctx, cancel := context.WithTimeout(rt.ctx, 15*time.Second)
			var err error
			if f.IsBin {
				err = rt.transport.Write(wctx, websocket.MessageBinary, f.Binary)
			} else {
				err = rt.transport.Write(wctx, websocket.MessageText, []byte(f.Text))
			}
			cancel()
			if err != nil {
				_ = rt.transport.Close(websocket.StatusInternalError, "route write failed")
				return
			}
		}
	}
}

// withLinkCredential adds the credential this daemon holds for a connected host to the hello that opens a routed session, because the client does not have it. A hello with a token of its own keeps it.
func withLinkCredential(hello, credential string) string {
	var env map[string]json.RawMessage
	if credential == "" || json.Unmarshal([]byte(hello), &env) != nil {
		return hello
	}
	if string(env["type"]) != `"`+string(protocol.EnvelopeHello)+`"` || env["authToken"] != nil {
		return hello
	}
	env["authToken"], _ = json.Marshal(credential)
	out, err := json.Marshal(env)
	if err != nil {
		return hello
	}
	return string(out)
}

func (d *Daemon) closeRoute(owner *wsClient, routeID string) error {
	rt, err := d.routeFor(owner, routeID)
	if err != nil {
		return err
	}
	d.conn.routesMu.Lock()
	delete(d.conn.routes, routeID)
	d.conn.routesMu.Unlock()
	rt.cancel()
	_ = rt.transport.Close(websocket.StatusNormalClosure, "route closed")
	return nil
}

// closeClientRoutes releases every route a disconnected client owned.
func (d *Daemon) closeClientRoutes(owner *wsClient) {
	if d.conn == nil {
		return
	}
	d.conn.routesMu.Lock()
	var owned []*hostRoute
	for id, rt := range d.conn.routes {
		if rt.owner == owner {
			owned = append(owned, rt)
			delete(d.conn.routes, id)
		}
	}
	d.conn.routesMu.Unlock()
	for _, rt := range owned {
		rt.cancel()
		_ = rt.transport.Close(websocket.StatusNormalClosure, "route owner disconnected")
	}
}

// --- RPC dispatch ---

func (d *Daemon) handleConnectedHostsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgDaemonClientsListReq:
		var req protocol.ConnectedClientsRequest
		_ = json.Unmarshal(sm.Data, &req)
		if req.Observe {
			client.mu.Lock()
			client.clientsSub = true
			client.clientsSubAll = req.IncludeInternal
			client.mu.Unlock()
		}
		d.sendSessionReply(client, protocol.MsgDaemonClientsListResp, sm.RequestID, d.connectedClientsSnapshot(client, req.IncludeInternal), nil)
		return true

	case protocol.MsgDaemonClientKickReq:
		var req protocol.DisconnectClientRequest
		_ = json.Unmarshal(sm.Data, &req)
		n, err := d.disconnectClients(client, req)
		d.sendSessionReply(client, protocol.MsgDaemonClientKickResp, sm.RequestID, map[string]int{"disconnected": n}, err)
		return true

	case protocol.MsgHubUpdateHostReq:
		var req protocol.UpdateConnectedHostRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgHubUpdateHostResp, sm.RequestID, nil, err)
			return true
		}
		if req.URL != nil && req.AuthToken == nil && !client.permissions().has(protocol.PermDaemonManage) {
			// A saved sign-in only goes along to an address chosen by a session that may see it.
			req.AuthToken = new(string)
		}
		saved, err := d.hub.UpdateHost(req)
		if err == nil {
			d.conn.links.Sync()
			if list := d.conn.links.Overlay([]protocol.ConnectedHost{saved}); len(list) == 1 {
				saved = list[0]
			}
		}
		d.sendHost(client, protocol.MsgHubUpdateHostResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgHubFleetSyncReq:
		var req protocol.FleetSync
		err := json.Unmarshal(sm.Data, &req)
		var res protocol.FleetSync
		if err == nil {
			res, err = d.conn.fleet.Receive(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgHubFleetSyncResp, sm.RequestID, res, err)
		return true

	case protocol.MsgHubRouteOpenReq:
		var req protocol.HostRouteOpenRequest
		_ = json.Unmarshal(sm.Data, &req)
		res, err := d.openRoute(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgHubRouteOpenResp, sm.RequestID, res, err)
		return true

	case protocol.MsgHubRouteFrame:
		// Normally intercepted by the read loop; kept so a frame that reaches the RPC path is still delivered.
		d.enqueueRouteFrame(client, sm)
		return true

	case protocol.MsgHubRouteCloseReq:
		var req protocol.HostRouteCloseRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.closeRoute(client, req.RouteID)
		d.sendSessionReply(client, protocol.MsgHubRouteCloseResp, sm.RequestID, map[string]bool{"closed": err == nil}, err)
		return true

	case protocol.MsgHubRouteCallReq:
		var req struct {
			HostID string          `json:"hostId"`
			Type   string          `json:"type"`
			Data   json.RawMessage `json:"data,omitempty"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		var out json.RawMessage
		var data any
		if len(req.Data) > 0 {
			data = req.Data
		}
		err := d.conn.links.Call(ctx, req.HostID, req.Type, data, &out)
		d.sendSessionReply(client, protocol.MsgHubRouteCallResp, sm.RequestID, out, err)
		return true

	case protocol.MsgNetTunnelTicketReq:
		t := d.conn.net.IssueTicket(client.id)
		d.sendSessionReply(client, protocol.MsgNetTunnelTicketResp, sm.RequestID, t, nil)
		return true
	}
	return d.handleTunnelExposureRPC(ctx, client, sm)
}

// attachNetTunnel redeems a tunnel_hello ticket and hands the socket to a tunnel session. It returns true when the socket was consumed (served or rejected).
func (d *Daemon) attachNetTunnel(ctx context.Context, client *wsClient, env protocol.Envelope) bool {
	var hello protocol.TunnelHelloPayload
	_ = json.Unmarshal(env.Payload, &hello)
	owner, ok := d.conn.net.RedeemTicket(hello.Ticket)
	if !ok {
		_ = client.transport.Close(websocket.StatusPolicyViolation, "tunnel ticket is invalid, expired, or already used")
		return true
	}
	// The ticket was issued to an authenticated session; this socket now belongs to the tunnel.
	d.releaseSocket(client)
	// The session's writer goroutine cancels ctx once sendCh closes, so the tunnel runs on its own context and ends when the socket closes.
	d.conn.net.Serve(context.WithoutCancel(ctx), client.transport, owner)
	return true
}
