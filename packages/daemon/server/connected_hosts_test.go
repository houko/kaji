//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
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

func TestDaemonDialsOutToRelayV2(t *testing.T) {
	rv := httptest.NewServer(relay.NewRendezvousServer())
	defer rv.Close()
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	// An explicitly enabled relay still connects at startup.
	if _, err := mgr.SetConfigValue("relay_enabled", true); err != nil {
		t.Fatal(err)
	}
	endpoint := "ws" + strings.TrimPrefix(rv.URL, "http")
	if _, err := mgr.SetConfigValue("relay_url", endpoint); err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	local := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	cfg, err := local.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	offer, err := local.GetPairingOffer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if offer.RelayURL != endpoint || offer.DirectURL != "" {
		t.Fatalf("pairing offer relay %q, want %q", offer.RelayURL, cfg.RelayURL)
	}

	invite := func() string {
		inv, err := local.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := relay.DecodePairingURL(inv.Link)
		if err != nil || decoded.AuthToken == "" || decoded.RelayURL != endpoint || decoded.DirectURL != "" {
			t.Fatal("invitation did not encode a relay-only pairing link")
		}
		return decoded.AuthToken
	}
	connectViaRelay := func(name, token string) *client.Client {
		var cl *client.Client
		waitFor(t, 10*time.Second, "relay client "+name, func() bool {
			c := client.New(client.Options{URL: offer.RelayURL, RelayPublicKey: offer.DaemonPublicKey, RelayServerID: offer.ServerID, AuthToken: token, ClientName: name}, client.EventHandlers{})
			cctx, ccancel := context.WithTimeout(ctx, 3*time.Second)
			defer ccancel()
			if err := c.Connect(cctx); err != nil {
				return false
			}
			cl = c
			return true
		})
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	first := invite()
	r1 := connectViaRelay("relay-one", first)
	r2 := connectViaRelay("relay-two", invite())
	if r1.ServerInfo().ServerID != d.ServerID() || r2.ServerInfo().ServerID != d.ServerID() {
		t.Fatal("relay clients reached the wrong daemon")
	}
	if _, err := r1.ListProjects(ctx); err != nil {
		t.Fatalf("rpc over relay: %v", err)
	}
	snap, err := local.ListConnectedClients(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	relayed := 0
	for _, s := range snap.Sessions {
		if s.Transport == protocol.SessionTransportRelay {
			relayed++
		}
	}
	if relayed != 2 {
		t.Fatalf("expected two isolated relay sessions, got %+v", snap.Sessions)
	}

	info := r1.ServerInfo()
	if info.IssuedCredential == "" || info.Access == nil || info.Access.Allows(protocol.PermAccessManage) {
		t.Fatal("expected a scoped device credential")
	}
	if _, err := local.ReloadDaemonConfig(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.ListProjects(ctx); err != nil {
		t.Fatalf("reload dropped live relay: %v", err)
	}
	_ = r1.Close()
	r1 = connectViaRelay("reconnected", info.IssuedCredential)
	if r1.ServerInfo().Access.PrincipalID != info.Access.PrincipalID {
		t.Fatal("reconnected as another principal")
	}
	if err := local.RevokePrincipal(ctx, info.Access.PrincipalID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "revocation", func() bool { return !r1.Connected() })
	for _, token := range []string{"", "invalid", first, info.IssuedCredential} {
		anonymous := client.New(client.Options{URL: offer.RelayURL, RelayPublicKey: offer.DaemonPublicKey, RelayServerID: offer.ServerID, AuthToken: token}, client.EventHandlers{})
		if err := anonymous.Connect(ctx); err == nil {
			_ = anonymous.Close()
			t.Fatal("unpaired relay admitted to passwordless host")
		}
	}

	// Disabling the relay stops the outbound presence.
	cfg.RelayEnabled = false
	if _, err := local.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "relay sessions closed", func() bool { return !r1.Connected() && !r2.Connected() })
}

func TestRelayWebSocketURL(t *testing.T) {
	got, err := relayWebSocketURL("relay.example.com:443", true, "srv", "conn_1")
	if err != nil {
		t.Fatal(err)
	}
	if got != "wss://relay.example.com:443/ws?connectionId=conn_1&role=server&serverId=srv&v=2" {
		t.Fatalf("unexpected url %s", got)
	}
	got, _ = relayWebSocketURL("https://relay.example.com", true, "srv", "")
	if got != "wss://relay.example.com/ws?role=server&serverId=srv&v=2" {
		t.Fatalf("unexpected url %s", got)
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
