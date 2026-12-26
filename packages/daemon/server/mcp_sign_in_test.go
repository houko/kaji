//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/mcp/signintest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type addHeaders map[string]string

func (h addHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// A session uses a server somebody signed in to without ever holding the token, also after the token ran out, and learns when the sign-in is over.
func TestSignInToMcpServer(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Docs", InitialSession: &protocol.SessionConfig{Provider: "demo"}})
	if err != nil || created.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	ws, session := created.Workspace, created.Session.ID

	remote := signintest.Start(t)
	docs, err := cl.SaveMcpServer(ctx, protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeDaemon, SignedIn: true, Config: protocol.McpServerConfig{URL: remote.MCPURL()}})
	if err != nil || docs.SignedIn {
		t.Fatalf("saved %+v, %v", docs, err)
	}
	if res, err := cl.TestMcpServer(ctx, docs); err != nil || !res.NeedsSignIn {
		t.Fatalf("test before the sign-in: %+v, %v", res, err)
	}
	if got := d.sharedMcpServers(ws.ID, session)["docs"]; got.URL != remote.MCPURL() || len(got.Headers) != 0 {
		t.Fatalf("a session gets %+v before the sign-in", got)
	}

	remote.Refuse(true)
	if _, err := cl.SignInMcpServer(ctx, docs, func(page string) { go signintest.Open(t, page) }); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("a refused sign-in: %v", err)
	}
	remote.Refuse(false)
	signIn := func() {
		t.Helper()
		res, err := cl.SignInMcpServer(ctx, docs, func(page string) { go signintest.Open(t, page) })
		if err != nil || strings.Join(res.Tools, ",") != signintest.Tool {
			t.Fatalf("sign in: %+v, %v", res, err)
		}
	}
	signIn()
	signedIn := func() bool {
		t.Helper()
		list, err := cl.ListMcpServers(ctx, protocol.SecretScopeDaemon, "")
		if err != nil || len(list) != 1 {
			t.Fatalf("list %+v, %v", list, err)
		}
		if b, _ := json.Marshal(list); strings.Contains(string(b), signintest.Prefix) {
			t.Fatalf("a client gets the token: %s", b)
		}
		return list[0].SignedIn
	}
	if !signedIn() {
		t.Fatal("the list does not say that somebody signed in")
	}
	if res, err := cl.TestMcpServer(ctx, docs); err != nil || res.Error != "" {
		t.Fatalf("test after the sign-in: %+v, %v", res, err)
	}

	// What the session gets leads to the daemon, with the session's own credential.
	got := d.sharedMcpServers(ws.ID, session)["docs"]
	if b, _ := json.Marshal(got); strings.Contains(string(b), signintest.Prefix) || !strings.HasPrefix(got.URL, "http://"+loopbackAddr(d.listenAddr)+"/") {
		t.Fatalf("a session gets %s", b)
	}
	call := func() error {
		c := mcp.NewClient(&mcp.Implementation{Name: "session", Version: "1"}, nil)
		s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: got.URL, HTTPClient: &http.Client{Transport: addHeaders(got.Headers)}}, nil)
		if err != nil {
			return err
		}
		defer s.Close()
		_, err = s.CallTool(ctx, &mcp.CallToolParams{Name: signintest.Tool, Arguments: map[string]any{}})
		return err
	}
	if err := call(); err != nil || remote.Calls() != 1 {
		t.Fatalf("call through the daemon: %v, %d calls", err, remote.Calls())
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, got.URL, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer guess")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a request without the session's credential: %v, %v", resp, err)
	}

	// A project that turned the server off, or has another of that name, does not get to it by the address either.
	project := protocol.SharedMcpServer{Name: "docs", Scope: protocol.SecretScopeProject, ScopeID: ws.ProjectID, Disabled: true, Config: protocol.McpServerConfig{Command: "project-docs"}}
	for _, disabled := range []bool{true, false} {
		project.Disabled = disabled
		if _, err := cl.SaveMcpServer(ctx, project); err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, got.URL, strings.NewReader("{}"))
		req.Header.Set("Authorization", got.Headers["Authorization"])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("the daemon's server answers %s while the project's is disabled=%v", resp.Status, disabled)
		}
	}
	if _, err := cl.DeleteMcpServer(ctx, project.Scope, project.ScopeID, project.Name); err != nil {
		t.Fatal(err)
	}
	if err := call(); err != nil {
		t.Fatalf("call after the project gave the name back: %v", err)
	}

	// The server drops the token early: one request fails and the next gets a new token. A client that tries again by itself does not notice.
	remote.Expire(false)
	err = call()
	if err != nil {
		err = call()
	}
	if err != nil || remote.Renewed() != 1 {
		t.Fatalf("call after the renewal: %v, %d renewals", err, remote.Renewed())
	}
	// It takes the whole sign-in back.
	remote.Expire(true)
	_, _ = call(), call()
	if signedIn() {
		t.Error("the sign-in is still listed after the server took it back")
	}
	if res, err := cl.TestMcpServer(ctx, docs); err != nil || !res.NeedsSignIn {
		t.Errorf("test after that: %+v, %v", res, err)
	}

	signIn()
	if err := cl.SignOutMcpServer(ctx, docs); err != nil || signedIn() {
		t.Errorf("sign out: %v", err)
	}
	// A sign-in belongs to one address.
	signIn()
	moved := docs
	moved.Config.URL = remote.URL + "/other"
	if _, err := cl.SaveMcpServer(ctx, moved); err != nil || signedIn() {
		t.Errorf("another address keeps the sign-in: %v", err)
	}
	if got := d.sharedMcpServers(ws.ID, session)["docs"].URL; got != moved.Config.URL {
		t.Errorf("a session gets %q", got)
	}
}

// A service that does not answer holds up its own server alone, and signing out meanwhile lasts.
func TestHangingSignInHoldsUpNoOtherServer(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	signIn := func(name string) (*signintest.Server, protocol.SharedMcpServer) {
		t.Helper()
		remote := signintest.Start(t)
		srv, err := cl.SaveMcpServer(ctx, protocol.SharedMcpServer{Name: name, Scope: protocol.SecretScopeDaemon, Config: protocol.McpServerConfig{URL: remote.MCPURL()}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cl.SignInMcpServer(ctx, srv, func(page string) { go signintest.Open(t, page) }); err != nil {
			t.Fatal(err)
		}
		// The token has run out, so its next use renews it.
		g, err := d.mcpGrantOf(srv, srv.Config.URL)
		if err != nil || g == nil {
			t.Fatalf("no sign-in is kept: %v", err)
		}
		g.Token.Expiry = time.Unix(1, 0)
		if err := d.keepMcpGrant(srv, g); err != nil {
			t.Fatal(err)
		}
		return remote, srv
	}
	remote, slow := signIn("slow")
	_, other := signIn("other")

	asked, resume := remote.Hang()
	defer resume()
	gone, leave := context.WithCancel(ctx)
	renewed := make(chan error, 1)
	go func() {
		_, err := d.mcpToken(gone, slow, slow.Config.URL)
		renewed <- err
	}()
	select {
	case <-asked:
	case err := <-renewed:
		t.Fatalf("the renewal ended early: %v", err)
	}
	// Whoever asked first is gone; the renewal goes on.
	leave()

	short, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if token, err := d.mcpToken(short, other, other.Config.URL); err != nil || token == nil {
		t.Fatalf("the other server gets no token: %v", err)
	}
	brief, end := context.WithTimeout(ctx, 50*time.Millisecond)
	defer end()
	if _, err := d.mcpToken(brief, slow, slow.Config.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second request during the renewal: %v", err)
	}

	signedOut := make(chan error, 1)
	go func() { signedOut <- cl.SignOutMcpServer(ctx, slow) }()
	select {
	case err := <-signedOut:
		t.Fatalf("signed out during the renewal: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	resume()
	if err := <-renewed; err != nil {
		t.Errorf("the renewal: %v", err)
	}
	if err := <-signedOut; err != nil {
		t.Errorf("sign out: %v", err)
	}
	if g, err := d.mcpGrantOf(slow, slow.Config.URL); err != nil || g != nil {
		t.Errorf("the sign-in is back after signing out: %v", err)
	}
}
