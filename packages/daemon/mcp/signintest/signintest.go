// Package signintest is an MCP server for tests that asks for an OAuth sign-in, together with the service that gives it: clients register themselves, the sign-in page agrees at once, and each refresh token works a single time.
package signintest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Prefix starts every token the server gives. Tests look for it where it must not be.
const Prefix = "signintest-"

// Tool is the one tool the server has.
const Tool = "find_page"

type Server struct {
	*httptest.Server

	mu        sync.Mutex
	code      string
	challenge string
	redirect  string
	access    string
	refresh   string
	renewed   int
	calls     int
	refuse    bool
	hang      *hang
}

type hang struct {
	asked, over chan struct{}
}

func Start(t testing.TB) *Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "docs", Version: "1"}, nil)
	s := &Server{}
	mcp.AddTool(srv, &mcp.Tool{Name: Tool, Description: "Find a page"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		s.mu.Lock()
		s.calls++
		s.mu.Unlock()
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "found"}}}, nil, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"resource": s.MCPURL(), "authorization_servers": []string{s.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{
			"issuer": s.URL, "authorization_endpoint": s.URL + "/authorize", "token_endpoint": s.URL + "/token", "registration_endpoint": s.URL + "/register",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var client map[string]any
		_ = json.NewDecoder(r.Body).Decode(&client)
		client["client_id"] = "kaji-test"
		reply(w, http.StatusCreated, client)
	})
	mux.HandleFunc("/authorize", s.authorize)
	mux.HandleFunc("/token", s.token)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		ok := s.access != "" && r.Header.Get("Authorization") == "Bearer "+s.access
		s.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+s.URL+`/.well-known/oauth-protected-resource/mcp"`)
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// MCPURL is the address of the MCP server.
func (s *Server) MCPURL() string { return s.URL + "/mcp" }

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	s.code, s.challenge, s.redirect = rand.Text(), q.Get("code_challenge"), q.Get("redirect_uri")
	back := url.Values{"state": {q.Get("state")}, "code": {s.code}}
	if s.refuse {
		back = url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}
	}
	s.mu.Unlock()
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	s.mu.Lock()
	h := s.hang
	s.mu.Unlock()
	if h != nil {
		h.asked <- struct{}{}
		<-h.over
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ok := false
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		ok = s.code != "" && r.Form.Get("code") == s.code && r.Form.Get("redirect_uri") == s.redirect && base64.RawURLEncoding.EncodeToString(sum[:]) == s.challenge
		s.code = ""
	case "refresh_token":
		if ok = s.refresh != "" && r.Form.Get("refresh_token") == s.refresh; ok {
			s.renewed++
		}
	}
	if !ok {
		s.access, s.refresh = "", ""
		reply(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	s.access, s.refresh = Prefix+rand.Text(), Prefix+rand.Text()
	reply(w, http.StatusOK, map[string]any{"access_token": s.access, "token_type": "Bearer", "refresh_token": s.refresh, "expires_in": 3600})
}

// Open does what a browser does with the sign-in page: it follows it to the address the client serves.
func Open(t testing.TB, page string) {
	resp, err := http.Get(page)
	if err != nil {
		t.Errorf("open the sign-in page: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.Contains(resp.Request.URL.Path, "authorize") {
		t.Errorf("the sign-in ended at %s with %s", resp.Request.URL.Path, resp.Status)
	}
}

// Refuse has the sign-in page say no from now on, or yes again.
func (s *Server) Refuse(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = refuse
}

// Hang has the service answer no request for a token until resume is called. Each request that waits is told on asked.
func (s *Server) Hang() (asked <-chan struct{}, resume func()) {
	h := &hang{asked: make(chan struct{}, 16), over: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hang = h
	return h.asked, sync.OnceFunc(func() {
		s.mu.Lock()
		s.hang = nil
		s.mu.Unlock()
		close(h.over)
	})
}

// Expire makes the access token given last useless before its time, and with it the refresh token when revoke is set.
func (s *Server) Expire(revoke bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.access = ""
	if revoke {
		s.refresh = ""
	}
}

// Renewed counts the refresh tokens that were used, and Calls the calls of Tool.
func (s *Server) Renewed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.renewed
}

func (s *Server) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}
