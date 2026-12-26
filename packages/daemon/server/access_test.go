//go:build !js

package server

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestEveryRequestIsClassified keeps the permission table in step with the protocol: every request message constant must have an explicit requirement, as Paseo enforces with `satisfies Record<InboundOperation, ...>`.
func TestEveryRequestIsClassified(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join("..", "..", "protocol", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("protocol sources not found: %v", err)
	}
	var missing []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if !strings.HasPrefix(name.Name, "Msg") || !strings.HasSuffix(name.Name, "Req") || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, _ := strconv.Unquote(lit.Value)
					if _, ok := inboundPermissions[v]; !ok {
						missing = append(missing, name.Name+" ("+v+")")
					}
				}
			}
		}
	}
	if len(missing) > 0 {
		t.Fatalf("request types without a permission requirement in inboundPermissions:\n%s", strings.Join(missing, "\n"))
	}
}

func TestSessionPermissionChecks(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer := newSessionPermissions(viewerPerms)
	if viewer.allowsInbound(protocol.MsgSessionPreferencesUpdateReq) {
		t.Fatal("viewer must not change shared defaults")
	}
	if viewer.allowsInbound(protocol.MsgProviderVerifyReq) {
		t.Fatal("a viewer cannot send a billable test prompt")
	}
	if !viewer.allowsInbound(protocol.MsgFetchSessionsReq) || !viewer.allowsInbound(protocol.MsgFileReadReq) {
		t.Fatal("viewer must read workspaces and files")
	}
	if viewer.allowsInbound(protocol.MsgCreateSessionReq) || viewer.allowsInbound(protocol.MsgFileWriteReq) || viewer.allowsInbound(protocol.MsgDaemonConfigSetReq) {
		t.Fatal("viewer must not write or manage")
	}
	if viewer.allowsInbound("future.unclassified.request") {
		t.Fatal("unclassified requests must be owner-only")
	}
	if !viewer.allowsInbound(protocol.MsgUnsubscribeReq) {
		t.Fatal("subscription release needs no permission")
	}
	if viewer.allowsOutbound(protocol.MsgScheduleUpdateEvent) || !viewer.allowsOutbound(protocol.MsgSessionUpdateEvent) {
		t.Fatal("outbound filtering is wrong for viewer")
	}
	owner := newSessionPermissions(protocol.AllDaemonPermissions)
	if !owner.allowsInbound("future.unclassified.request") {
		t.Fatal("owner must be allowed unclassified requests")
	}
	var none sessionPermissions
	if none.allowsOutbound(protocol.MsgSessionUpdateEvent) {
		t.Fatal("unauthenticated sockets must not receive broadcasts")
	}
	if binaryFrameAllowed(viewer, protocol.EncodeTerminalFrame(protocol.TerminalOpInput, 1, []byte("ls\n"))) {
		t.Fatal("viewer must not type into terminals")
	}
	moveBegin, _ := json.Marshal(protocol.FileBeginMeta{Path: protocol.SessionMovePartPatch, Size: 1, Direction: "download", MoveID: "mv-1234", SHA256: "x"})
	writer := newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite})
	if binaryFrameAllowed(writer, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, 1, moveBegin)) {
		t.Fatal("session move parts must need workspace.manage, like session.import")
	}
	if !binaryFrameAllowed(owner, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, 1, moveBegin)) {
		t.Fatal("owner must upload session move parts")
	}
	if binaryFrameAllowed(writer, protocol.EncodeRemoteDesktopAck(1, 1)) || !binaryFrameAllowed(owner, protocol.EncodeRemoteDesktopAck(1, 1)) {
		t.Fatal("remote desktop frames must need daemon.manage, like starting the stream")
	}
}

func setPassword(t *testing.T, home, pw string) {
	t.Helper()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPassword(pw); err != nil {
		t.Fatal(err)
	}
}

func dialAs(t *testing.T, d *Daemon, token string, handlers client.EventHandlers) (*client.Client, error) {
	t.Helper()
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: token, ClientType: protocol.ClientMobile}, handlers)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl, nil
}

func TestPasswordAndLocalCredentialAdmission(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)

	if _, err := dialAs(t, d, "", client.EventHandlers{}); err == nil {
		t.Fatal("tokenless hello admitted on a password-protected daemon")
	}
	if _, err := dialAs(t, d, "wrong", client.EventHandlers{}); err == nil {
		t.Fatal("wrong password admitted")
	}
	cred := config.ReadLocalCredentialForTarget(home, d.WSURL())
	if cred == "" {
		t.Fatal("daemon did not publish a local credential for its own address")
	}
	if got := config.ReadLocalCredentialForTarget(home, "ws://127.0.0.1:1/ws"); got != "" {
		t.Fatal("local credential offered for a different daemon address")
	}
	cl, err := dialAs(t, d, cred, client.EventHandlers{})
	if err != nil {
		t.Fatalf("local credential rejected: %v", err)
	}
	if acc := cl.ServerInfo().Access; acc == nil || acc.PrincipalID != protocol.OwnerPrincipalID || !acc.Allows(protocol.PermAccessManage) {
		t.Fatalf("local credential is not owner: %+v", acc)
	}
	if _, err := dialAs(t, d, "s3cret", client.EventHandlers{}); err != nil {
		t.Fatalf("password rejected: %v", err)
	}

	// Provider hooks must authenticate too.
	url := "http://" + d.Addr() + "/hooks/activity"
	resp, err := http.Post(url, "application/json", strings.NewReader(`{"event":"stop"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated hook: status %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"event":"stop"}`))
	req.Header.Set("Authorization", "Bearer "+cred)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hook with local credential: status %d", resp.StatusCode)
	}

	d.Close()
	if config.ReadLocalCredential(home) != "" {
		t.Fatal("local credential left behind after Close")
	}
}

func TestPairingInvitationScopesAndRevocation(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	owner, err := dialAs(t, d, "s3cret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Label: "Demo phone", Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Offer.AuthToken == "" || inv.Link == "" {
		t.Fatalf("invitation offer missing token or link: %+v", inv)
	}
	pending, err := owner.ListInvitations(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending invitations = %v, %v", pending, err)
	}

	var mu sync.Mutex
	var events []string
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{
		OnProjectUpdate:  func(protocol.Project) { mu.Lock(); events = append(events, "project"); mu.Unlock() },
		OnScheduleUpdate: func(protocol.Schedule) { mu.Lock(); events = append(events, "schedule"); mu.Unlock() },
	})
	if err != nil {
		t.Fatalf("invitation rejected: %v", err)
	}
	info := viewer.ServerInfo()
	if info.IssuedCredential == "" || info.Access == nil || info.Access.Allows(protocol.PermWorkspaceWrite) || !info.Access.Allows(protocol.PermWorkspaceRead) {
		t.Fatalf("viewer admission wrong: %+v", info)
	}
	if _, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{}); err == nil {
		t.Fatal("invitation redeemed twice")
	}

	if _, err := viewer.ListProjects(ctx); err != nil {
		t.Fatalf("viewer cannot list projects: %v", err)
	}
	if _, err := viewer.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("viewer created a project: %v", err)
	}
	if _, err := viewer.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOwner}); err == nil {
		t.Fatal("viewer escalated through an invitation")
	}

	// Broadcasts are filtered: the viewer opts into both events but only sees project updates, not automation events.
	if _, err := viewer.SubscribeSessionEvents(ctx, []string{protocol.MsgProjectUpdateEvent, protocol.MsgScheduleUpdateEvent}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.CreateSchedule(ctx, protocol.Schedule{Name: "nightly", Cron: "0 3 * * *", Cwd: t.TempDir(), Provider: "claude", Prompt: "audit"}); err != nil {
		t.Logf("schedule create: %v", err)
	}
	if _, err := owner.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir(), Name: "demo"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		got := append([]string(nil), events...)
		mu.Unlock()
		if strings.Contains(strings.Join(got, ","), "schedule") {
			t.Fatalf("viewer received an automation event: %v", got)
		}
		if len(got) > 0 && got[len(got)-1] == "project" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("viewer never received project_update: %v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}

	snap, err := owner.ListConnectedClients(ctx, true, false)
	clients := snap.Sessions
	if err != nil {
		t.Fatal(err)
	}
	var sawViewer bool
	for _, c := range clients {
		if c.PrincipalName == "Demo phone" && c.Transport == "local" {
			sawViewer = true
		}
	}
	if !sawViewer {
		t.Fatalf("viewer session missing from clients list: %+v", clients)
	}

	devices, err := owner.ListPrincipals(ctx)
	if err != nil || len(devices) != 1 || devices[0].Name != "Demo phone" || !devices[0].Online {
		t.Fatalf("principals = %+v, %v", devices, err)
	}
	principalID := devices[0].ID

	// The issued device credential authenticates later sessions.
	again, err := dialAs(t, d, info.IssuedCredential, client.EventHandlers{})
	if err != nil {
		t.Fatalf("device credential rejected: %v", err)
	}
	if again.ServerInfo().IssuedCredential != "" {
		t.Fatal("credential re-issued on reconnect")
	}

	// Widening the grant takes effect on live sessions.
	if _, err := owner.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: principalID, Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceManage}}); err != nil {
		t.Fatal(err)
	}
	if _, err := again.CreateProject(ctx, protocol.CreateProjectRequest{Path: t.TempDir()}); err != nil {
		t.Fatalf("updated grant not applied: %v", err)
	}

	if err := owner.RevokePrincipal(ctx, principalID); err != nil {
		t.Fatal(err)
	}
	sctx, scancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer scancel()
	if _, err := again.ListProjects(sctx); err == nil {
		t.Fatal("revoked session still answered")
	}
	if _, err := dialAs(t, d, info.IssuedCredential, client.EventHandlers{}); err == nil {
		t.Fatal("revoked credential admitted")
	}
}

func TestExpiredAndRevokedInvitations(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "pw")
	d := startTestDaemon(t, home)
	res, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	owner, err := dialAs(t, d, "pw", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.RevokeInvitation(ctx, res.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := dialAs(t, d, res.Offer.AuthToken, client.EventHandlers{}); err == nil {
		t.Fatal("revoked invitation admitted")
	}
	if _, err := d.store.ListInvitations(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateInvitation(protocol.CreateInvitationRequest{Permissions: []protocol.DaemonPermission{"root.everything"}}); err == nil {
		t.Fatal("unknown permission accepted")
	}
}

// TestRevokedDeviceWithoutPassword guards the passwordless fallback: a revoked device credential must be rejected rather than admitted as owner when it reconnects.
func TestRevokedDeviceWithoutPassword(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	info := viewer.ServerInfo()
	if info.Access == nil || info.Access.Allows(protocol.PermWorkspaceWrite) || info.IssuedCredential == "" {
		t.Fatalf("viewer admission wrong: %+v", info)
	}
	again, err := dialAs(t, d, info.IssuedCredential, client.EventHandlers{})
	if err != nil {
		t.Fatalf("device credential rejected: %v", err)
	}
	if acc := again.ServerInfo().Access; acc == nil || acc.PrincipalID != info.Access.PrincipalID || acc.Allows(protocol.PermAccessManage) {
		t.Fatalf("device credential not scoped to its principal: %+v", acc)
	}
	if ok, err := d.store.RevokePrincipal(info.Access.PrincipalID); err != nil || !ok {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	if cl, err := dialAs(t, d, info.IssuedCredential, client.EventHandlers{}); err == nil {
		t.Fatalf("revoked device credential admitted: %+v", cl.ServerInfo().Access)
	}
	if cl, err := dialAs(t, d, "", client.EventHandlers{}); err != nil || !cl.ServerInfo().Access.Allows(protocol.PermAccessManage) {
		t.Fatalf("tokenless hello on a passwordless daemon must stay owner: %v", err)
	}
}

// serveFrom serves d's own port as clients at the address from see it, with header set as a proxy would, and returns the WebSocket URL.
func serveFrom(t *testing.T, d *Daemon, from, host string, header ...string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr, r.Host = net.JoinHostPort(from, "5000"), host
		for _, name := range header {
			r.Header.Set(name, "203.0.113.9")
		}
		d.httpServer.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// TestAdmissionByOrigin goes through where a client can be and what it can present, because a mistake in one combination gives the wrong rights.
func TestAdmissionByOrigin(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	origins := []struct {
		name, url string
		here      bool
	}{
		{"this computer", serveFrom(t, d, "127.0.0.1", "localhost:6767"), true},
		{"this computer over IPv6", serveFrom(t, d, "::1", "[::1]:6767"), true},
		{"the LAN", serveFrom(t, d, "192.168.1.20", "192.168.1.10:6767"), false},
		{"a public address", serveFrom(t, d, "203.0.113.9", "198.51.100.7:6767"), false},
		{"a proxy", serveFrom(t, d, "127.0.0.1", "localhost:6767", "X-Forwarded-For"), false},
		{"a tunnel", serveFrom(t, d, "127.0.0.1", "localhost:6767", "Cf-Connecting-Ip"), false},
		{"a proxy that keeps the Host", serveFrom(t, d, "127.0.0.1", "192.168.1.10:6767"), false},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// hello returns what the daemon grants, nil when it refuses.
	hello := func(url, token string) *protocol.SessionAccess {
		cl := client.New(client.Options{URL: url, AuthToken: token, ClientType: protocol.ClientMobile}, client.EventHandlers{})
		defer cl.Close()
		if err := cl.Connect(ctx); err != nil {
			return nil
		}
		return cl.ServerInfo().Access
	}
	// answersFirst reports whether a socket that sent no hello gets an answer to a request.
	answersFirst := func(url string) bool {
		conn, _, err := websocket.Dial(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		req, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: json.RawMessage(`{"type":"` + protocol.MsgProjectListReq + `","requestId":"1"}`)})
		if err := conn.Write(ctx, websocket.MessageText, req); err != nil {
			t.Fatal(err)
		}
		_, _, err = conn.Read(ctx)
		return err == nil
	}
	activity := func(url, token string) int {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http"+strings.TrimSuffix(strings.TrimPrefix(url, "ws"), "/ws")+"/hooks/activity", strings.NewReader(`{"event":"x"}`))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	status := func(ok bool) int {
		if ok {
			return http.StatusOK
		}
		return http.StatusUnauthorized
	}
	viewer, _ := protocol.PresetPermissions(protocol.PresetViewer)
	for _, password := range []string{"", "hunter2"} {
		t.Setenv("KAJI_PASSWORD", password)
		for _, o := range origins {
			t.Run(o.name+", password "+strconv.FormatBool(password != ""), func(t *testing.T) {
				open := o.here && password == ""
				for _, token := range []string{"", "anything"} {
					if got := hello(o.url, token); (got != nil) != open || open && got.PrincipalID != protocol.OwnerPrincipalID {
						t.Errorf("hello with token %q: %+v, want owner %v", token, got, open)
					}
					if got := activity(o.url, token); got != status(open) {
						t.Errorf("activity with token %q: %d, want %d", token, got, status(open))
					}
				}
				if got := answersFirst(o.url); got != open {
					t.Errorf("a request before the hello was answered: %v, want %v", got, open)
				}
				if got := hello(o.url, d.localCredential); got == nil || got.PrincipalID != protocol.OwnerPrincipalID {
					t.Errorf("local credential: %+v", got)
				}
				if got := activity(o.url, d.localCredential); got != http.StatusOK {
					t.Errorf("activity with the local credential: %d", got)
				}
				if password != "" {
					if got := hello(o.url, password); got == nil || got.PrincipalID != protocol.OwnerPrincipalID {
						t.Errorf("password: %+v", got)
					}
				}
				inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
				if err != nil {
					t.Fatal(err)
				}
				if got := hello(o.url, inv.Offer.AuthToken); got == nil || !slices.Equal(got.Permissions, viewer) {
					t.Errorf("invitation of a viewer: %+v", got)
				}
			})
		}
	}
}

func TestReachableAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:6767", "192.168.1.10:6767", "desk.local:6767"} {
		if got := reachableAddr(addr); got != addr {
			t.Errorf("reachableAddr(%s) = %s", addr, got)
		}
	}
	for _, addr := range []string{"0.0.0.0:6767", "[::]:6767"} {
		got := reachableAddr(addr)
		if len(deviceAddrs(addr == "0.0.0.0:6767")) > 0 && isWildcardAddr(got) || !strings.HasSuffix(got, ":6767") {
			t.Errorf("reachableAddr(%s) = %s", addr, got)
		}
	}
}

// Another daemon gets no address at which this one would ask it for a credential.
func TestSelfAddressesNeedNoCredential(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:6767", "[::]:6767", "192.0.2.10:6767", "127.0.0.1:6767"} {
		d := &Daemon{listenAddr: listen}
		for _, u := range d.selfAddresses(t.Context(), protocol.ConnectedHost{URL: "ws://192.0.2.1:6767/ws"}) {
			if !strings.HasPrefix(u, "ssh://") {
				t.Errorf("listening on %s, the daemon announces %s", listen, u)
			}
		}
	}
}
