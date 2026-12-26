//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func dialTestClient(t *testing.T, ctx context.Context, opts client.Options, h client.EventHandlers) *client.Client {
	t.Helper()
	cl := client.New(opts, h)
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConnectedClientsListObserveAndDisconnect(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	changes := make(chan protocol.ConnectedClientsSnapshot, 8)
	desktop := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop, ClientName: "Studio", Platform: "macos"}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgDaemonClientsChanged {
				var snap protocol.ConnectedClientsSnapshot
				if json.Unmarshal(sm.Data, &snap) == nil {
					changes <- snap
				}
			}
		},
	})
	snap, err := desktop.ListConnectedClients(ctx, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 || !snap.Sessions[0].IsCurrentSession || snap.Sessions[0].Name != "Studio" || snap.Sessions[0].Transport != protocol.SessionTransportLocal {
		t.Fatalf("unexpected snapshot: %+v", snap.Sessions)
	}

	_ = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientMobile, ClientName: "Phone"}, client.EventHandlers{})
	_ = dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})

	var phoneSession string
	waitFor(t, 5*time.Second, "phone in clients.changed", func() bool {
		select {
		case s := <-changes:
			for _, x := range s.Sessions {
				if x.Name == "Phone" {
					phoneSession = x.SessionID
				}
				if x.ClientType == protocol.ClientCLI {
					t.Fatalf("CLI sessions are internal and must be hidden: %+v", x)
				}
			}
		default:
		}
		return phoneSession != ""
	})
	all, err := desktop.ListConnectedClients(ctx, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Sessions) != 3 || !all.Sessions[0].IsCurrentSession {
		t.Fatalf("includeInternal should list all three sessions, current first: %+v", all.Sessions)
	}

	d2 := startTestDaemon(t, t.TempDir())
	a := dialTestClient(t, ctx, client.Options{URL: d2.WSURL(), ClientName: "A"}, client.EventHandlers{})
	b := dialTestClient(t, ctx, client.Options{URL: d2.WSURL(), ClientName: "B"}, client.EventHandlers{})
	list, _ := a.ListConnectedClients(ctx, false, false)
	if err := a.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: list.Sessions[0].SessionID}); err == nil {
		t.Fatal("disconnecting the current session must be refused")
	}
	var bID string
	for _, s := range list.Sessions {
		if s.Name == "B" {
			bID = s.SessionID
		}
	}
	if err := a.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: bID}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "B disconnected", func() bool { return !b.Connected() })
}

func TestDirectClientMetaClassifiesTransport(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:5000":   protocol.SessionTransportLocal,
		"[::1]:5000":       protocol.SessionTransportLocal,
		"100.101.102.3:80": protocol.SessionTransportTailscale,
		"192.168.1.20:80":  protocol.SessionTransportDirect,
	}
	for addr, want := range cases {
		if got := directClientMeta(addr).transport; got != want {
			t.Errorf("%s: got %s want %s", addr, got, want)
		}
	}
}

func TestConnectedHostLinksRoutesAndIdentityPinning(t *testing.T) {
	a := startTestDaemon(t, t.TempDir())
	b := startTestDaemon(t, t.TempDir())
	c := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	changed := make(chan struct{}, 32)
	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgHubHostsChanged {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		},
	})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	hostState := func() protocol.ConnectedHost {
		list, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range list {
			if h.ID == host.ID {
				return h
			}
		}
		t.Fatalf("host %s missing", host.ID)
		return protocol.ConnectedHost{}
	}
	waitFor(t, 10*time.Second, "link online", func() bool { return hostState().Status == "online" })
	if got := hostState().ServerID; got != b.ServerID() {
		t.Fatalf("pinned serverId %q, want %q", got, b.ServerID())
	}
	select {
	case <-changed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected hub.hosts.changed events")
	}

	// Forwarded call over the persistent link, by serverId.
	if _, err := b.store.SaveProject(protocol.Project{ID: "p-remote", Name: "remote-project", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	var projects []protocol.Project
	if err := cl.RouteCall(ctx, b.ServerID(), protocol.MsgProjectListReq, nil, &projects); err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].Name != "remote-project" {
		t.Fatalf("route call returned %+v", projects)
	}

	// A full routed session: a second client talks to B through A.
	routed := client.New(client.Options{Dialer: client.RouteDialer(cl, host.ID), ClientName: "via A"}, client.EventHandlers{})
	if err := routed.Connect(ctx); err != nil {
		t.Fatalf("routed connect: %v", err)
	}
	if routed.ServerInfo().ServerID != b.ServerID() {
		t.Fatalf("routed session reached %s", routed.ServerInfo().ServerID)
	}
	if list, err := routed.ListProjects(ctx); err != nil || len(list) != 1 {
		t.Fatalf("routed rpc: %v %+v", err, list)
	}
	_ = routed.Close()

	// MCP delegation sees the host.
	hosts, err := mcpRemoteHosts{d: a}.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].ServerID != b.ServerID() {
		t.Fatalf("mcp list_hosts: %v %+v", err, hosts)
	}

	// Pointing the saved host at another daemon keeps the pinned identity and refuses it.
	cURL := c.WSURL()
	if _, err := cl.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: host.ID, URL: &cURL}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "identity error", func() bool { return hostState().Status == "error" })
	if !strings.Contains(hostState().Error, "identity changed") {
		t.Fatalf("unexpected error %q", hostState().Error)
	}
	if err := cl.RouteCall(ctx, host.ID, protocol.MsgProjectListReq, nil, nil); err == nil {
		t.Fatal("calls to a host with a rejected identity must fail")
	}
	if _, err := cl.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: host.ID, ReplaceIdentity: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "replaced identity online", func() bool {
		h := hostState()
		return h.Status == "online" && h.ServerID == c.ServerID()
	})

	// Self registration is refused.
	self, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "self", URL: a.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "self rejected", func() bool {
		list, _ := cl.ListHubHosts(ctx)
		for _, h := range list {
			if h.ID == self.ID {
				return h.Status == "error" && strings.Contains(h.Error, "local daemon")
			}
		}
		return false
	})

	// Disabling stops the link.
	off := true
	if _, err := cl.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: host.ID, Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if st := hostState().Status; st != "disabled" {
		t.Fatalf("disabled host status %q", st)
	}
}

// The client that opens a route does not know the credential of the host, only this daemon does.
func TestRouteToPasswordProtectedHost(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	a, b := startTestDaemon(t, t.TempDir()), startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})
	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL(), AuthToken: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "link online", func() bool {
		list, err := cl.ListHubHosts(ctx)
		return err == nil && len(list) == 1 && list[0].Status == "online"
	})
	routed := dialTestClient(t, ctx, client.Options{Dialer: client.RouteDialer(cl, host.ID), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if _, err := routed.ListProjects(ctx); err != nil {
		t.Fatal(err)
	}
	wrong := client.New(client.Options{Dialer: client.RouteDialer(cl, host.ID), AuthToken: "wrong"}, client.EventHandlers{})
	if err := wrong.Connect(ctx); err == nil {
		_ = wrong.Close()
		t.Fatal("the host's credential replaced the one the client sent")
	}
}

func TestNetworkTunnelForwardsTCPWithFlowControl(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	nt, err := cl.OpenNetTunnel(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer nt.Close()

	conn, err := nt.Dial(ctx, "127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	// 3 MiB exceeds both the 512 KiB stream window and a single frame, so it only completes if window updates flow both ways.
	payload := bytes.Repeat([]byte("kaji-tunnel-"), 3*1024*1024/12)
	go func() {
		_, _ = conn.Write(payload)
		_ = conn.(interface{ CloseWrite() error }).CloseWrite()
	}()
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: got %d bytes want %d", len(got), len(payload))
	}
	_ = conn.Close()

	// Two concurrent streams stay independent.
	c1, err := nt.Dial(ctx, "localhost", port)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := nt.Dial(ctx, "127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = c1.Write([]byte("one"))
	_, _ = c2.Write([]byte("two"))
	buf := make([]byte, 3)
	if _, err := io.ReadFull(c2, buf); err != nil || string(buf) != "two" {
		t.Fatalf("stream 2 got %q %v", buf, err)
	}
	if _, err := io.ReadFull(c1, buf); err != nil || string(buf) != "one" {
		t.Fatalf("stream 1 got %q %v", buf, err)
	}

	// Cloud metadata is blocked by policy; closed ports report a refusal.
	if _, err := nt.Dial(ctx, "169.254.169.254", 80); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("metadata destination must be blocked, got %v", err)
	}
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	if _, err := nt.Dial(ctx, "127.0.0.1", closedPort); err == nil {
		t.Fatal("dialing a closed port must fail")
	}

	// Tickets are single use.
	var ticket protocol.NetTunnelTicket
	if err := cl.Call(ctx, protocol.MsgNetTunnelTicketReq, nil, &ticket); err != nil {
		t.Fatal(err)
	}
	if _, ok := d.conn.net.RedeemTicket(ticket.Ticket); !ok {
		t.Fatal("fresh ticket must redeem")
	}
	if _, ok := d.conn.net.RedeemTicket(ticket.Ticket); ok {
		t.Fatal("ticket must not redeem twice")
	}
}

func TestTunnelExposureRPCs(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})

	providers, err := cl.ListTunnelProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, p := range providers {
		ids = append(ids, p.ID)
		if !p.Available && p.Reason == "" {
			t.Fatalf("unavailable provider %s needs a reason", p.ID)
		}
	}
	if strings.Join(ids, ",") != "cloudflared,tailscale" {
		t.Fatalf("providers %v", ids)
	}
	if _, err := cl.OpenTunnelExposure(ctx, protocol.TunnelExposureOpenRequest{ProviderID: "nope", Port: 3000}); err == nil {
		t.Fatal("unknown provider must fail")
	}
	if _, err := cl.OpenTunnelExposure(ctx, protocol.TunnelExposureOpenRequest{ProviderID: "cloudflared", Host: "a b", Port: 3000}); err == nil {
		t.Fatal("invalid host must fail")
	}
	if _, err := cl.OpenTunnelExposure(ctx, protocol.TunnelExposureOpenRequest{ID: "service:x:y", ProviderID: "cloudflared", Port: 3000}); err == nil {
		t.Fatal("service ids are reserved")
	}
	list, err := cl.ListTunnelExposures(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("exposures %v %+v", err, list)
	}
	if closed, err := cl.CloseTunnelExposure(ctx, "missing"); err != nil || closed {
		t.Fatalf("closing a missing exposure: %v %v", closed, err)
	}
	if _, err := cl.OpenScriptTunnel(ctx, protocol.ScriptTunnelRequest{WorkspaceID: "missing", ScriptID: "dev"}); err == nil {
		t.Fatal("script tunnel for a missing workspace must fail")
	}
}

func TestServiceTunnelSlug(t *testing.T) {
	if got := serviceTunnelSlug("Dev Server", "main", "My App"); got != "dev-server--my-app" {
		t.Fatalf("slug %q", got)
	}
	if got := serviceTunnelSlug("web", "feat/login", "kaji"); got != "web--feat-login--kaji" {
		t.Fatalf("slug %q", got)
	}
	long := serviceTunnelSlug(strings.Repeat("script", 10), "branch", strings.Repeat("project", 10))
	if len(long) > 63 || !strings.Contains(long, "--") {
		t.Fatalf("long slug %q", long)
	}
}

func TestRoutedFramesKeepOrderAndNeedAnOnlineLink(t *testing.T) {
	a := startTestDaemon(t, t.TempDir())
	b := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})
	offline, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "nowhere", URL: "ws://127.0.0.1:1/ws"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.OpenRoute(ctx, offline.ID); err == nil {
		t.Fatal("a route to a host whose link is not online must be refused")
	}

	host, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "link online", func() bool {
		list, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range list {
			if h.ID == host.ID {
				return h.Status == "online"
			}
		}
		return false
	})

	rt, err := cl.OpenRoute(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close(websocket.StatusNormalClosure, "")
	write := func(env protocol.Envelope) {
		b, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	// The destination answers pings inline, so pong order mirrors the order the frames reached it.
	const n = 200
	write(protocol.Envelope{Type: protocol.EnvelopeHello, ClientID: "ordered", ClientType: protocol.ClientCLI, ProtocolVersion: protocol.ProtocolVersion})
	for i := 1; i <= n; i++ {
		write(protocol.Envelope{Type: protocol.EnvelopePing, Timestamp: int64(i)})
	}
	var next int64 = 1
	for next <= n {
		_, data, err := rt.Read(ctx)
		if err != nil {
			t.Fatalf("read after %d pongs: %v", next-1, err)
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil || env.Type != protocol.EnvelopePong {
			continue
		}
		if env.Timestamp != next {
			t.Fatalf("pong %d arrived where %d was expected: routed frames were reordered", env.Timestamp, next)
		}
		next++
	}
}

// TestHostSignInsNeedDaemonManage checks every answer and event that carries connected hosts.
func TestHostSignInsNeedDaemonManage(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const token, tunnel, basic, query = "host-token", "tunnel-secret", "basic-secret", "query-secret"
	device := func(perms ...protocol.DaemonPermission) (*client.Client, chan []byte) {
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		events := make(chan []byte, 64)
		return dialTestClient(t, ctx, client.Options{URL: d.WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgHubHostsChanged {
				select {
				case events <- sm.Data:
				default:
				}
			}
		}}), events
	}
	owner, ownerEvents := device(protocol.AllDaemonPermissions...)
	reader, readerEvents := device(protocol.PermDaemonRead)
	tunnels, _ := device(protocol.PermDaemonRead, protocol.PermTunnelManage)

	secrets := func(v any) int {
		raw, ok := v.([]byte)
		if !ok {
			raw, _ = json.Marshal(v)
		}
		n := 0
		for _, s := range []string{token, tunnel, basic, query} {
			if bytes.Contains(raw, []byte(s)) {
				n++
			}
		}
		return n
	}
	if _, err := owner.AddHubHost(ctx, protocol.ConnectedHost{ID: "a", Name: "A", URL: "anytls://" + tunnel + "@127.0.0.1:1/?daemon=127.0.0.1:2", AuthToken: token}); err != nil {
		t.Fatal(err)
	}
	added, err := tunnels.AddHubHost(ctx, protocol.ConnectedHost{ID: "b", URL: "ws://me:" + basic + "@127.0.0.1:1/ws?key=" + query, AuthToken: token})
	if err != nil {
		t.Fatal(err)
	}
	if secrets(added) != 0 || added.URL != "ws://me@127.0.0.1:1/ws" || added.Name != added.URL {
		t.Errorf("add: %+v", added)
	}
	name := "B2"
	if updated, err := tunnels.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: "b", Name: &name}); err != nil || updated.Name != name || secrets(updated) != 0 {
		t.Errorf("update: %+v, %v", updated, err)
	}
	if probed, err := tunnels.ProbeHubHosts(ctx); err != nil || len(probed) != 2 || secrets(probed) != 0 {
		t.Errorf("probe: %+v, %v", probed, err)
	}
	for who, cl := range map[string]*client.Client{"reader": reader, "tunnels": tunnels} {
		if list, err := cl.ListHubHosts(ctx); err != nil || len(list) != 2 || secrets(list) != 0 {
			t.Errorf("list for %s: %+v, %v", who, list, err)
		}
	}
	if list, err := owner.ListHubHosts(ctx); err != nil || secrets(list) != 4 {
		t.Errorf("list for the owner: %+v, %v", list, err)
	}

	d.broadcastHostsChanged()
	waitFor(t, 5*time.Second, "an event with both hosts for the owner", func() bool { return secrets(<-ownerEvents) == 4 })
	waitFor(t, 5*time.Second, "an event with both hosts for the reader", func() bool {
		raw := <-readerEvents
		if secrets(raw) != 0 {
			t.Fatalf("event for the reader: %s", raw)
		}
		return bytes.Contains(raw, []byte(`"id":"b"`))
	})

	// The saved sign-in stays with its address unless a session that may see it says otherwise.
	for _, c := range []struct {
		cl   *client.Client
		want string
	}{{owner, token}, {tunnels, ""}} {
		address := "ws://127.0.0.1:2/ws"
		if _, err := c.cl.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: "b", URL: &address}); err != nil {
			t.Fatal(err)
		}
		list, err := owner.ListHubHosts(ctx)
		i := slices.IndexFunc(list, func(h protocol.ConnectedHost) bool { return h.ID == "b" })
		if err != nil || i < 0 || list[i].URL != address || list[i].AuthToken != c.want {
			t.Errorf("after the address changed: %+v, %v", list, err)
		}
	}
}

// TestHostLinkKeepsItsPairing adds a host with an invitation, which works once, and has the link come back after a restart.
func TestHostLinkKeepsItsPairing(t *testing.T) {
	home := t.TempDir()
	a, b := startTestDaemon(t, home), startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	inv, err := b.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	cl := dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})
	if _, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "B", URL: b.WSURL(), AuthToken: inv.Offer.AuthToken}); err != nil {
		t.Fatal(err)
	}
	online := func(cl *client.Client) func() bool {
		return func() bool {
			list, err := cl.ListHubHosts(ctx)
			return err == nil && len(list) == 1 && list[0].Status == "online" && strings.HasPrefix(list[0].AuthToken, deviceTokenPrefix)
		}
	}
	waitFor(t, 10*time.Second, "link online with its own credential", online(cl))
	a.Close()
	a = startTestDaemon(t, home)
	waitFor(t, 10*time.Second, "link online after a restart", online(dialTestClient(t, ctx, client.Options{URL: a.WSURL()}, client.EventHandlers{})))
}

func TestNetworkTunnelEndsWithItsGrant(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	port := d.listener.Addr().(*net.TCPAddr).Port
	for name, end := range map[string]func(id string) error{
		"revoked": func(id string) error { return owner.RevokePrincipal(ctx, id) },
		"narrowed": func(id string) error {
			_, err := owner.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: id, Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermTunnelManage}})
			if err != nil {
				t.Fatal(err)
			}
			device := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
			nt, err := device.OpenNetTunnel(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer nt.Close()
			conn, err := nt.Dial(ctx, "127.0.0.1", port)
			if err != nil {
				t.Fatal(err)
			}
			if err := end(device.ServerInfo().Access.PrincipalID); err != nil {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var ne net.Error
			if _, err := conn.Read(make([]byte, 1)); err == nil || errors.As(err, &ne) && ne.Timeout() {
				t.Fatalf("the tunnel is still open: %v", err)
			}
		})
	}
}
