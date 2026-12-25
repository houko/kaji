//go:build !js

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startMCPAccessDaemon(t *testing.T) *Daemon {
	t.Helper()
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func TestMCPClientTokenScopesTools(t *testing.T) {
	d := startMCPAccessDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Issued over the socket RPC, as Settings and the CLI do.
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	res, err := cl.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{Name: "Reviewer", Preset: protocol.MCPClientRead})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Token, mcpTokenPrefix) || res.URLSource != protocol.MCPURLSourceListen || res.Insecure {
		t.Fatalf("unexpected response: %+v", res)
	}
	if res.URL != "http://"+d.Addr()+"/mcp/sessions" || !strings.Contains(res.Commands.Claude, res.Token) || !strings.Contains(res.Commands.Codex, res.URL) {
		t.Fatalf("commands do not embed the endpoint and token: %+v", res.Commands)
	}
	if exp := res.Principal.ExpiresAt; exp == nil || exp.Sub(time.Now()) < 29*24*time.Hour || exp.Sub(time.Now()) > 31*24*time.Hour {
		t.Fatalf("sign-ins default to 30 days: %v", exp)
	}

	cs, err := connectSessionMCP(ctx, res.URL, res.Token)
	if err != nil {
		t.Fatalf("MCP client token rejected: %v", err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "list_sessions") || slices.Contains(names, "create_session") {
		t.Fatalf("read-only client got the wrong tools: %v", names)
	}
	cs.Close()

	list, err := cl.ListPrincipals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(list, func(p protocol.AccessPrincipal) bool { return p.ID == res.PrincipalID })
	if idx < 0 || list[idx].Kind != protocol.PrincipalKindMCPClient || list[idx].LastSeenAt == nil {
		t.Fatalf("principal not listed with kind and last seen: %+v", list)
	}

	// Revocation reuses the principal revoke and takes effect on the next request.
	if err := cl.RevokePrincipal(ctx, res.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if _, err := connectSessionMCP(ctx, res.URL, res.Token); err == nil {
		t.Fatal("a revoked token must be rejected")
	}
}

func TestMCPClientExpiredTokenRejected(t *testing.T) {
	d := startMCPAccessDaemon(t)
	past := time.Now().Add(-time.Minute).UTC()
	token := mcpTokenPrefix + "expired"
	if err := d.store.CreatePrincipal(protocol.AccessPrincipal{
		ID:          "pr-expired",
		Name:        "Old",
		Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead},
		CreatedAt:   past.Add(-time.Hour),
		Kind:        protocol.PrincipalKindMCPClient,
		ExpiresAt:   &past,
	}, token); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := mcpTestRequest("127.0.0.1:50000", d.Addr())
	req.Header.Set("Authorization", "Bearer "+token)
	d.sessionMCPHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token: got %d", rec.Code)
	}
}

func mcpTestRequest(remote, host string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "http://"+host+"/mcp/sessions", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`))
	req.RemoteAddr = remote
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	return req
}

func TestMCPWithoutPasswordRequiresTokenOffLoopback(t *testing.T) {
	d := startMCPAccessDaemon(t)
	h := d.sessionMCPHandler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, mcpTestRequest("127.0.0.1:50000", d.Addr()))
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("a loopback client without a password keeps owner access")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, mcpTestRequest("192.168.1.20:50000", "192.168.1.10:6767"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a LAN client without a token must be rejected, got %d", rec.Code)
	}

	// A tunnel connects from loopback but forwards a remote client.
	req := mcpTestRequest("127.0.0.1:50000", d.Addr())
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a forwarded client without a token must be rejected, got %d", rec.Code)
	}

	res, err := d.CreateMCPClient(protocol.CreateMCPClientRequest{Name: "LAN session", Preset: protocol.MCPClientSupervised, ExpiresInDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	req = mcpTestRequest("192.168.1.20:50000", "192.168.1.10:6767")
	req.Header.Set("Authorization", "Bearer "+res.Token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatal("a LAN client with a principal token must be accepted")
	}
}

func TestMCPFailedBearerAttemptsAreThrottled(t *testing.T) {
	d := startMCPAccessDaemon(t)
	h := d.sessionMCPHandler()
	for i := 0; i < mcpAuthMaxFailures; i++ {
		req := mcpTestRequest("192.168.1.30:50000", "192.168.1.10:6767")
		req.Header.Set("Authorization", "Bearer "+mcpTokenPrefix+"guess")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: got %d", i, rec.Code)
		}
	}
	res, err := d.CreateMCPClient(protocol.CreateMCPClientRequest{Name: "Late", Preset: protocol.MCPClientRead})
	if err != nil {
		t.Fatal(err)
	}
	req := mcpTestRequest("192.168.1.30:50001", "192.168.1.10:6767")
	req.Header.Set("Authorization", "Bearer "+res.Token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("a throttled address is blocked even with a valid token, got %d", rec.Code)
	}
	// Other addresses are unaffected.
	req = mcpTestRequest("192.168.1.31:50000", "192.168.1.10:6767")
	req.Header.Set("Authorization", "Bearer "+res.Token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusTooManyRequests || rec.Code == http.StatusUnauthorized {
		t.Fatalf("another address must not be throttled, got %d", rec.Code)
	}

	// Clients behind a tunnel share its loopback peer; their failures must not lock out clients on this machine.
	for i := 0; i < mcpAuthMaxFailures; i++ {
		req := mcpTestRequest("127.0.0.1:50000", d.Addr())
		req.Header.Set("X-Forwarded-For", "203.0.113.7")
		req.Header.Set("Authorization", "Bearer "+mcpTokenPrefix+"guess")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, mcpTestRequest("127.0.0.1:50001", d.Addr()))
	if rec.Code == http.StatusTooManyRequests || rec.Code == http.StatusUnauthorized {
		t.Fatalf("a local client must not be throttled by forwarded failures, got %d", rec.Code)
	}
}

func TestMCPClientIssuerCannotEscalate(t *testing.T) {
	d := startMCPAccessDaemon(t)
	viewer := newSessionPermissions([]protocol.DaemonPermission{protocol.PermAccessManage, protocol.PermWorkspaceRead})
	if _, err := d.issueMCPClient(viewer, "pr-viewer", protocol.CreateMCPClientRequest{Preset: protocol.MCPClientFull}); err == nil {
		t.Fatal("an issuer cannot grant permissions it does not hold")
	}
	if _, err := d.issueMCPClient(viewer, "pr-viewer", protocol.CreateMCPClientRequest{Preset: protocol.MCPClientRead}); err != nil {
		t.Fatal(err)
	}
}

func TestInsecureEndpoint(t *testing.T) {
	cases := map[string]bool{
		"http://127.0.0.1:6767/mcp/sessions":        false,
		"http://localhost:6767/mcp/sessions":        false,
		"http://[::1]:6767/mcp/sessions":            false,
		"https://kaji.example.com/mcp/sessions":     false,
		"http://192.168.1.10:6767/mcp/sessions":     true,
		"http://studio.tailnet.ts.net/mcp/sessions": true,
	}
	for in, want := range cases {
		if got := insecureEndpoint(in); got != want {
			t.Errorf("%s: got %v want %v", in, got, want)
		}
	}
}
