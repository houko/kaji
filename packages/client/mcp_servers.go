package client

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListMcpServers returns the shared MCP servers of the daemon or of one project.
func (c *Client) ListMcpServers(ctx context.Context, scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, error) {
	var out protocol.McpServerListResponse
	err := c.Call(ctx, protocol.MsgMcpServerListReq, protocol.McpServerListRequest{Scope: scope, ScopeID: scopeID}, &out)
	return out.Servers, err
}

// SaveMcpServer adds a shared MCP server or replaces the one of the same scope and name.
func (c *Client) SaveMcpServer(ctx context.Context, srv protocol.SharedMcpServer) (protocol.SharedMcpServer, error) {
	var out protocol.McpServerSetResponse
	err := c.Call(ctx, protocol.MsgMcpServerSetReq, protocol.McpServerSetRequest{Server: srv}, &out)
	return out.Server, err
}

// DeleteMcpServer removes a shared MCP server and reports whether it existed.
func (c *Client) DeleteMcpServer(ctx context.Context, scope protocol.SecretScope, scopeID, name string) (bool, error) {
	var out protocol.McpServerDeleteResponse
	err := c.Call(ctx, protocol.MsgMcpServerDeleteReq, protocol.McpServerDeleteRequest{Scope: scope, ScopeID: scopeID, Name: name}, &out)
	return out.Deleted, err
}

// TestMcpServer lets the daemon start or reach a server and list its tools. It may take a minute.
func (c *Client) TestMcpServer(ctx context.Context, srv protocol.SharedMcpServer) (protocol.McpServerTestResponse, error) {
	var out protocol.McpServerTestResponse
	err := c.Call(ctx, protocol.MsgMcpServerTestReq, protocol.McpServerTestRequest{Server: srv}, &out)
	return out, err
}

// SignInMcpServer signs in to a saved server with OAuth and lists its tools. open shows the user the page to sign in at, in a browser on this computer: it returns to an address served here, so the daemon may run elsewhere. ctx bounds the wait for the user.
func (c *Client) SignInMcpServer(ctx context.Context, srv protocol.SharedMcpServer, open func(page string)) (protocol.McpServerTestResponse, error) {
	var out protocol.McpServerTestResponse
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return out, err
	}
	host := ln.Addr().String()
	state := make(chan string, 1)
	answers := make(chan protocol.McpSignInFinishRequest, 1)
	hs := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.Host != host || r.URL.Path != "/callback" {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		select {
		case want := <-state:
			state <- want
			if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(want)) != 1 {
				http.Error(w, "This page belongs to another sign-in", http.StatusBadRequest)
				return
			}
		case <-r.Context().Done():
			return
		}
		select {
		case answers <- protocol.McpSignInFinishRequest{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss"), Error: q.Get("error")}:
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Return to Kaji. You may close this tab.")
	})}
	go func() { _ = hs.Serve(ln) }()
	defer func() {
		// The browser still reads the page above.
		stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(stop)
	}()

	var started protocol.McpSignInStartResponse
	if err := c.Call(ctx, protocol.MsgMcpSignInStartReq, protocol.McpSignInStartRequest{Scope: srv.Scope, ScopeID: srv.ScopeID, Name: srv.Name, RedirectURL: "http://" + host + "/callback"}, &started); err != nil {
		return out, err
	}
	page, err := url.Parse(started.URL)
	if err != nil || page.Scheme != "https" && page.Scheme != "http" {
		return out, errors.New("the server's sign-in page has no web address")
	}
	state <- page.Query().Get("state")
	open(started.URL)
	select {
	case answer := <-answers:
		answer.ID = started.ID
		err = c.Call(ctx, protocol.MsgMcpSignInFinishReq, answer, &out)
		return out, err
	case <-ctx.Done():
		return out, ctx.Err()
	}
}

// SearchMcpDirectory looks for MCP servers in the official registry, by a part of their name. cursor is NextCursor of the page before, or empty.
func (c *Client) SearchMcpDirectory(ctx context.Context, query, cursor string) (protocol.McpDirectorySearchResponse, error) {
	var out protocol.McpDirectorySearchResponse
	err := c.Call(ctx, protocol.MsgMcpDirectorySearchReq, protocol.McpDirectorySearchRequest{Query: query, Cursor: cursor}, &out)
	return out, err
}

// SignOutMcpServer drops the daemon's sign-in to a server.
func (c *Client) SignOutMcpServer(ctx context.Context, srv protocol.SharedMcpServer) error {
	return c.Call(ctx, protocol.MsgMcpSignOutReq, protocol.McpSignOutRequest{Scope: srv.Scope, ScopeID: srv.ScopeID, Name: srv.Name}, nil)
}
