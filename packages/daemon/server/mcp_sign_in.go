//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/oauth2"
	"golang.org/x/sync/semaphore"
)

const (
	// mcpSignInTimeout is how long the browser may take.
	mcpSignInTimeout = 10 * time.Minute
	// mcpRenewTimeout is how long a service may take to renew a token.
	mcpRenewTimeout = 30 * time.Second
	// mcpServersPath serves sessions the shared MCP servers somebody signed in to, as mcpServersPath/<scope>/<name>.
	mcpServersPath = "/mcp/servers/"
)

var errMcpSignInOver = errors.New("the sign-in to this MCP server has ended: sign in again in Settings > MCP servers or with kaji mcp login")

// mcpGrant is a sign-in to an MCP server, as it is kept sealed.
type mcpGrant struct {
	// URL is the address it was given for. It is sent to no other.
	URL          string           `json:"url"`
	ClientID     string           `json:"clientId"`
	ClientSecret string           `json:"clientSecret,omitempty"`
	TokenURL     string           `json:"tokenUrl"`
	AuthStyle    oauth2.AuthStyle `json:"authStyle"`
	Token        *oauth2.Token    `json:"token"`
}

// mcpSignIns holds the sign-ins a browser is still busy with.
type mcpSignIns struct {
	mu    sync.Mutex
	flows map[string]*mcpSignIn
	// use serializes, by mcpGrantKey, the use of a kept grant: a refresh token may work only once. A service that hangs holds up its own server alone.
	use map[string]*semaphore.Weighted
}

// lock waits until nobody else uses the grant of key. The caller calls unlock when it is done.
func (s *mcpSignIns) lock(ctx context.Context, key string) (unlock func(), err error) {
	s.mu.Lock()
	use := s.use[key]
	if use == nil {
		if s.use == nil {
			s.use = make(map[string]*semaphore.Weighted)
		}
		use = semaphore.NewWeighted(1)
		s.use[key] = use
	}
	s.mu.Unlock()
	if err := use.Acquire(ctx, 1); err != nil {
		return nil, fmt.Errorf("the sign-in to this MCP server is being renewed: %w", err)
	}
	return func() { use.Release(1) }, nil
}

type mcpSignIn struct {
	srv    protocol.SharedMcpServer
	answer chan *auth.AuthorizationResult
	cancel context.CancelFunc
	// done is closed once grant, tools and err are final.
	done  chan struct{}
	grant *mcpGrant
	tools []protocol.McpTool
	err   error
}

func mcpGrantKey(srv protocol.SharedMcpServer) string {
	return "mcp.sign-in/" + string(srv.Scope) + "/" + srv.ScopeID + "/" + srv.Name
}

// mcpGrantOf reads the sign-in of srv, nil when there is none for its address.
func (d *Daemon) mcpGrantOf(srv protocol.SharedMcpServer, address string) (*mcpGrant, error) {
	if srv.Config.Type != "http" {
		return nil, nil
	}
	raw, ok, err := d.secrets.GetInternal(mcpGrantKey(srv))
	if err != nil || !ok {
		return nil, err
	}
	var g mcpGrant
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return nil, fmt.Errorf("read the sign-in to %s: %w", srv.Name, err)
	}
	if g.URL != address || g.Token == nil {
		return nil, nil
	}
	return &g, nil
}

func (d *Daemon) keepMcpGrant(srv protocol.SharedMcpServer, g *mcpGrant) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return d.secrets.SetInternal(mcpGrantKey(srv), string(raw))
}

// endMcpSignIn forgets the sign-in of srv once nobody uses it, so that a renewal under way does not bring it back.
func (d *Daemon) endMcpSignIn(ctx context.Context, srv protocol.SharedMcpServer) error {
	unlock, err := d.mcpSignIns.lock(ctx, mcpGrantKey(srv))
	if err != nil {
		return err
	}
	defer unlock()
	return d.forgetMcpGrant(srv)
}

// forgetMcpGrant is for callers that hold the lock of the grant.
func (d *Daemon) forgetMcpGrant(srv protocol.SharedMcpServer) error {
	return d.secrets.DeleteInternal(mcpGrantKey(srv))
}

// mcpToken is a token for srv at address that works now, renewed if need be, or nil when nobody signed in to it.
func (d *Daemon) mcpToken(ctx context.Context, srv protocol.SharedMcpServer, address string) (*oauth2.Token, error) {
	waiting, stop := context.WithTimeout(ctx, mcpRenewTimeout)
	defer stop()
	unlock, err := d.mcpSignIns.lock(waiting, mcpGrantKey(srv))
	if err != nil {
		return nil, err
	}
	defer unlock()
	g, err := d.mcpGrantOf(srv, address)
	if err != nil || g == nil {
		return nil, err
	}
	if g.Token.Valid() {
		return g.Token, nil
	}
	if g.Token.RefreshToken == "" {
		return nil, errors.Join(errMcpSignInOver, d.forgetMcpGrant(srv))
	}
	cfg := oauth2.Config{ClientID: g.ClientID, ClientSecret: g.ClientSecret, Endpoint: oauth2.Endpoint{TokenURL: g.TokenURL, AuthStyle: g.AuthStyle}}
	// A caller that gives up must not lose the answer: the service may have taken the old refresh token already.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpRenewTimeout)
	defer cancel()
	next, err := cfg.TokenSource(ctx, g.Token).Token()
	if err != nil {
		var refused *oauth2.RetrieveError
		if errors.As(err, &refused) && refused.ErrorCode == "invalid_grant" {
			return nil, errors.Join(errMcpSignInOver, d.forgetMcpGrant(srv))
		}
		return nil, fmt.Errorf("renew the sign-in to %s: %w", srv.Name, err)
	}
	g.Token = next
	// Kept before its first use: the refresh token it replaces may not work again.
	return next, d.keepMcpGrant(srv, g)
}

// mcpTokenRefused takes note that srv did not accept token although it had not run out: the next use renews it, or the sign-in ends when that is not possible. It returns what to tell the session.
func (d *Daemon) mcpTokenRefused(ctx context.Context, srv protocol.SharedMcpServer, address string, token *oauth2.Token) error {
	unlock, err := d.mcpSignIns.lock(ctx, mcpGrantKey(srv))
	if err != nil {
		return err
	}
	defer unlock()
	g, err := d.mcpGrantOf(srv, address)
	if err != nil || g == nil {
		return errors.Join(errMcpSignInOver, err)
	}
	if g.Token.RefreshToken == "" {
		return errors.Join(errMcpSignInOver, d.forgetMcpGrant(srv))
	}
	if g.Token.AccessToken == token.AccessToken {
		g.Token.Expiry = time.Unix(1, 0)
		if err := d.keepMcpGrant(srv, g); err != nil {
			return err
		}
	}
	return errors.New("the server no longer accepts the token it gave; the next call gets a new one, so try again")
}

// startMcpSignIn begins to sign in to a saved server and returns the page the user's browser has to open. The client serves redirect, where that page sends the browser in the end.
func (d *Daemon) startMcpSignIn(ctx context.Context, srv protocol.SharedMcpServer, redirect string) (protocol.McpSignInStartResponse, error) {
	var out protocol.McpSignInStartResponse
	if u, err := url.Parse(redirect); err != nil || u.Scheme != "http" || !isLoopbackHost(u.Hostname()) || u.Port() == "" {
		return out, errors.New("the browser has to return to an address of the computer it runs on, such as http://127.0.0.1:4000/callback")
	}
	if srv.Config.Type != "http" {
		return out, errors.New("only an MCP server with a URL of type http can be signed in to")
	}
	dir, cfg, redact, err := d.mcpServerAsSessionsGetIt(srv)
	if err != nil {
		return out, err
	}
	flowCtx, cancel := context.WithTimeout(context.Background(), mcpSignInTimeout)
	flow := &mcpSignIn{srv: srv, answer: make(chan *auth.AuthorizationResult, 1), cancel: cancel, done: make(chan struct{})}
	pages := make(chan string, 1)
	asked := false
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName:              "Kaji",
			RedirectURIs:            []string{redirect},
			GrantTypes:              []string{"authorization_code", "refresh_token"},
			ResponseTypes:           []string{"code"},
			TokenEndpointAuthMethod: "none",
		}},
		RequestRefreshToken:   true,
		AcceptUnadvertisedIss: true,
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			if asked {
				return nil, errors.New("the server asks for more permissions than it just gave")
			}
			asked = true
			pages <- args.URL
			select {
			case res := <-flow.answer:
				return res, nil
			case <-ctx.Done():
				return nil, errors.New("nobody signed in")
			}
		},
		NewTokenSource: func(ctx context.Context, c *oauth2.Config, t *oauth2.Token) (oauth2.TokenSource, error) {
			flow.grant = &mcpGrant{URL: cfg.URL, ClientID: c.ClientID, ClientSecret: c.ClientSecret, TokenURL: c.Endpoint.TokenURL, AuthStyle: c.Endpoint.AuthStyle, Token: t}
			return oauth2.StaticTokenSource(t), nil
		},
	})
	if err != nil {
		cancel()
		return out, err
	}
	go func() {
		defer cancel()
		flow.tools, flow.err = providers.ProbeMCPServer(flowCtx, dir, cfg, handler)
		if flow.err != nil {
			flow.err = errors.New(redact(flow.err.Error()))
		}
		close(flow.done)
	}()
	select {
	case page := <-pages:
		id := uuid.NewString()
		d.mcpSignIns.mu.Lock()
		if d.mcpSignIns.flows == nil {
			d.mcpSignIns.flows = make(map[string]*mcpSignIn)
		}
		d.mcpSignIns.flows[id] = flow
		d.mcpSignIns.mu.Unlock()
		context.AfterFunc(flowCtx, func() { d.takeMcpSignIn(id) })
		return protocol.McpSignInStartResponse{ID: id, URL: page}, nil
	case <-flow.done:
		if flow.err == nil {
			return out, errors.New("the server works without a sign-in")
		}
		return out, flow.err
	case <-ctx.Done():
		cancel()
		return out, ctx.Err()
	}
}

func (d *Daemon) takeMcpSignIn(id string) *mcpSignIn {
	d.mcpSignIns.mu.Lock()
	defer d.mcpSignIns.mu.Unlock()
	flow := d.mcpSignIns.flows[id]
	delete(d.mcpSignIns.flows, id)
	return flow
}

// finishMcpSignIn ends a sign-in with what the browser brought back and lists the server's tools.
func (d *Daemon) finishMcpSignIn(ctx context.Context, flow *mcpSignIn, req protocol.McpSignInFinishRequest) (protocol.McpServerTestResponse, error) {
	defer flow.cancel()
	var out protocol.McpServerTestResponse
	if req.Code == "" {
		if req.Error == "" {
			req.Error = "no answer"
		}
		return out, fmt.Errorf("the server did not sign you in: %s", req.Error)
	}
	flow.answer <- &auth.AuthorizationResult{Code: req.Code, State: req.State, Iss: req.Iss}
	select {
	case <-flow.done:
	case <-ctx.Done():
		return out, ctx.Err()
	}
	if flow.err != nil {
		return out, flow.err
	}
	if flow.grant == nil {
		return out, errors.New("the server gave no token")
	}
	unlock, err := d.mcpSignIns.lock(ctx, mcpGrantKey(flow.srv))
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := d.keepMcpGrant(flow.srv, flow.grant); err != nil {
		return out, fmt.Errorf("keep the sign-in: %w", err)
	}
	d.logger().Info("signed in to an mcp server", "scope", flow.srv.Scope, "scopeId", flow.srv.ScopeID, "name", flow.srv.Name)
	return protocol.McpServerTestResponse{}.WithTools(flow.tools), nil
}

func isLoopbackHost(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// signedInMcpServer is what a session gets for a server somebody signed in to: the daemon itself, which adds a token that still works to each request. The session never holds the token.
func (d *Daemon) signedInMcpServer(srv protocol.SharedMcpServer, sessionID string) protocol.McpServerConfig {
	return protocol.McpServerConfig{
		Type:       "http",
		URL:        "http://" + loopbackAddr(d.listenAddr) + mcpServersPath + string(srv.Scope) + "/" + srv.Name + "?callerSessionId=" + url.QueryEscape(sessionID),
		Headers:    map[string]string{"Authorization": "Bearer " + d.sessions.SessionToken(sessionID)},
		AlwaysLoad: srv.Config.AlwaysLoad,
	}
}

// signedInMcpHandler passes the requests of sessions on to the servers of signedInMcpServer.
func (d *Daemon) signedInMcpHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callerID := strings.TrimSpace(r.URL.Query().Get("callerSessionId"))
		if !d.sessions.VerifySessionToken(callerID, bearerToken(r)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		snap, _ := d.sessions.Get(callerID)
		srv, cfg, ok := d.sharedMcpServerOf(snap.WorkspaceID, protocol.SecretScope(r.PathValue("scope")), r.PathValue("name"))
		if !ok {
			http.Error(w, "this MCP server is off or gone", http.StatusNotFound)
			return
		}
		target, err := url.Parse(cfg.URL)
		if err != nil {
			http.Error(w, "the URL of this MCP server is not valid", http.StatusBadGateway)
			return
		}
		token, err := d.mcpToken(r.Context(), srv, cfg.URL)
		if err == nil && token == nil {
			err = errMcpSignInOver
		}
		if err != nil {
			d.logger().Warn("mcp server not reached", "server", srv.Name, "err", err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		proxy := httputil.ReverseProxy{
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL, p.Out.Host = target, ""
				p.Out.Header.Del("Authorization")
				for k, v := range cfg.Headers {
					p.Out.Header.Set(k, v)
				}
				token.SetAuthHeader(p.Out)
			},
			// Answers may be streams of events.
			FlushInterval: -1,
			ModifyResponse: func(resp *http.Response) error {
				if resp.StatusCode != http.StatusUnauthorized {
					return nil
				}
				// Passed on, it would have the agent start a sign-in of its own.
				return d.mcpTokenRefused(resp.Request.Context(), srv, cfg.URL, token)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				http.Error(w, err.Error(), http.StatusBadGateway)
			},
			ErrorLog: slog.NewLogLogger(d.logger().Handler(), slog.LevelWarn),
		}
		proxy.ServeHTTP(w, r)
	})
}
