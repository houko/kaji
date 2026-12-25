//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Outside agent access to /mcp/sessions (T3 Code docs/user/outside-agents.md): Claude Code, Codex CLI or any MCP client signs in with a bearer credential bound to an access principal, which scopes its tools and session modes and can be revoked in Settings.

// mcpTokenPrefix marks bearer credentials minted for outside MCP clients. They authenticate only on /mcp/sessions, never a socket hello.
const mcpTokenPrefix = "kji_mcp_"

const (
	// mcpAuthMaxFailures failed bearer attempts from one address within mcpAuthWindow block it until the window ends.
	mcpAuthMaxFailures = 10
	mcpAuthWindow      = time.Minute
	// principalSeenInterval throttles LastSeenAt writes for clients that send a request per tool call.
	principalSeenInterval = time.Minute
)

// authFailureLimiter counts failed bearer attempts per remote host in fixed windows.
type authFailureLimiter struct {
	mu    sync.Mutex
	hosts map[string]*authFailureWindow
}

type authFailureWindow struct {
	start    time.Time
	failures int
}

// blocked reports whether host used up its failed attempts in the current window.
func (l *authFailureLimiter) blocked(host string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hosts[host]
	if w == nil || now.Sub(w.start) >= mcpAuthWindow {
		return false
	}
	return w.failures >= mcpAuthMaxFailures
}

// fail records one failed attempt from host.
func (l *authFailureLimiter) fail(host string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hosts == nil {
		l.hosts = make(map[string]*authFailureWindow)
	}
	for h, w := range l.hosts {
		if now.Sub(w.start) >= mcpAuthWindow {
			delete(l.hosts, h)
		}
	}
	w := l.hosts[host]
	if w == nil {
		w = &authFailureWindow{start: now}
		l.hosts[host] = w
	}
	w.failures++
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// forwardingHeaders are set by reverse proxies and tunnels (cloudflared, Tailscale serve/funnel, nginx); a request carrying one did not originate on this machine even when its TCP peer is loopback.
var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Cf-Connecting-Ip", "Tailscale-User-Login"}

// isLocalRequest reports whether r came straight from this machine: a loopback peer addressing a loopback host, with no proxy forwarding headers.
func isLocalRequest(r *http.Request) bool {
	ip := net.ParseIP(strings.Trim(remoteHost(r), "[]"))
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	return isLoopbackAlias(parseHostnameFromHostHeader(r.Host)) && !isForwarded(r)
}

// isForwarded reports whether r carries a proxy or tunnel forwarding header.
func isForwarded(r *http.Request) bool {
	for _, h := range forwardingHeaders {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

func bearerToken(r *http.Request) string {
	if token := strings.TrimSpace(r.Header.Get("X-Kaji-Token")); token != "" {
		return token
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

// serveExternalMCP authenticates an outside MCP request (no calling session). A principal credential (MCP client or paired device) yields that principal's scoped session; the local credential or daemon password yields the owner. Without a daemon password, only requests from this machine get owner access without a credential. Failed attempts are throttled per address and tokens are never logged.
func (d *Daemon) serveExternalMCP(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	host := remoteHost(r)
	if isForwarded(r) {
		// Every client behind a tunnel or proxy shares its loopback peer address; count their failures apart so they cannot lock out clients on this machine.
		host += " (forwarded)"
	}
	if d.mcpAuthFailures.blocked(host, now) {
		http.Error(w, "too many failed authentication attempts", http.StatusTooManyRequests)
		return
	}
	reject := func() {
		d.mcpAuthFailures.fail(host, now)
		d.logger().Warn("mcp authentication failed", "remote", host)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}
	token := bearerToken(r)
	switch {
	case strings.HasPrefix(token, mcpTokenPrefix) || strings.HasPrefix(token, deviceTokenPrefix):
		p, ok := d.principalForBearer(token, now)
		if !ok {
			reject()
			return
		}
		// The session ID header is how in-daemon sessions behind a proxy identify themselves; an outside client must not borrow a session's identity.
		r.Header.Del(mcp.SessionIDHeader)
		d.mcp.ServeHTTP(w, r.WithContext(mcp.WithPrincipal(r.Context(), p)))
		return
	case token != "" && (config.MatchesLocalCredential(d.localCredential, token) || (d.cfgMgr.PasswordConfigured() && d.cfgMgr.VerifyPassword(token))):
	case d.cfgMgr.PasswordConfigured() || !isLocalRequest(r):
		reject()
		return
	}
	d.mcp.ServeHTTP(w, r)
}

// principalForBearer resolves a bearer credential to its unexpired principal and records when it was last used.
func (d *Daemon) principalForBearer(token string, now time.Time) (protocol.AccessPrincipal, bool) {
	p, ok, err := d.store.PrincipalForCredential(token)
	if err != nil || !ok || p.Expired(now) {
		return protocol.AccessPrincipal{}, false
	}
	if p.LastSeenAt == nil || now.Sub(*p.LastSeenAt) >= principalSeenInterval {
		seen := now.UTC()
		p.LastSeenAt = &seen
		// Re-read under accessMu so a concurrent grant update or revocation is never overwritten by this stale copy.
		d.accessMu.Lock()
		if cur, ok, err := d.store.GetPrincipal(p.ID); err == nil && ok {
			cur.LastSeenAt = &seen
			_ = d.store.SavePrincipal(cur)
		}
		d.accessMu.Unlock()
	}
	return p, true
}

// activePrincipal re-reads a principal for MCP tool calls; revoked and expired principals no longer resolve.
func (d *Daemon) activePrincipal(id string) (protocol.AccessPrincipal, bool) {
	p, ok, err := d.store.GetPrincipal(id)
	if err != nil || !ok || p.Expired(time.Now()) {
		return protocol.AccessPrincipal{}, false
	}
	return p, true
}

// CreateMCPClient issues an outside MCP client on behalf of the daemon owner (used by tests).
func (d *Daemon) CreateMCPClient(req protocol.CreateMCPClientRequest) (protocol.CreateMCPClientResponse, error) {
	return d.issueMCPClient(newSessionPermissions(protocol.AllDaemonPermissions), protocol.OwnerPrincipalID, req)
}

func (d *Daemon) handleMCPClientCreate(client *wsClient, sm protocol.SessionMessage) {
	var req protocol.CreateMCPClientRequest
	if err := json.Unmarshal(sm.Data, &req); err != nil {
		d.sendSessionReply(client, protocol.MsgAccessMCPClientCreateResp, sm.RequestID, nil, err)
		return
	}
	client.mu.Lock()
	issuer := client.principalID
	client.mu.Unlock()
	res, err := d.issueMCPClient(client.permissions(), issuer, req)
	d.sendSessionReply(client, protocol.MsgAccessMCPClientCreateResp, sm.RequestID, res, err)
}

// issueMCPClient creates a principal for an outside MCP client and returns its one-time bearer token with ready-to-paste setup commands. The issuer can only grant permissions it holds.
func (d *Daemon) issueMCPClient(issuerPerms sessionPermissions, issuer string, req protocol.CreateMCPClientRequest) (protocol.CreateMCPClientResponse, error) {
	preset := req.Preset
	if preset == "" {
		preset = protocol.MCPClientSupervised
	}
	perms, maxMode, err := protocol.MCPClientPresetGrant(preset)
	if err != nil {
		return protocol.CreateMCPClientResponse{}, err
	}
	if !issuerPerms.covers(perms) {
		return protocol.CreateMCPClientResponse{}, errors.New("cannot grant permissions this session does not hold")
	}
	days := req.ExpiresInDays
	if days <= 0 {
		days = protocol.DefaultMCPClientDays
	}
	if days > protocol.MaxMCPClientDays {
		days = protocol.MaxMCPClientDays
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "MCP client"
	}
	token, err := randomToken(mcpTokenPrefix)
	if err != nil {
		return protocol.CreateMCPClientResponse{}, err
	}
	now := time.Now().UTC()
	expires := now.AddDate(0, 0, days)
	p := protocol.AccessPrincipal{
		ID:             "pr-" + uuid.NewString()[:8],
		Name:           name,
		Permissions:    protocol.NormalizePermissions(perms),
		CreatedAt:      now,
		InvitedBy:      issuer,
		ClientType:     protocol.ClientMCP,
		Kind:           protocol.PrincipalKindMCPClient,
		MaxSessionMode: maxMode,
		ExpiresAt:      &expires,
	}
	if err := d.store.CreatePrincipal(p, token); err != nil {
		return protocol.CreateMCPClientResponse{}, err
	}
	endpoint, source := d.mcpEndpointURL()
	return protocol.CreateMCPClientResponse{
		PrincipalID: p.ID,
		Principal:   p,
		Token:       token,
		URL:         endpoint,
		URLSource:   source,
		Insecure:    insecureEndpoint(endpoint),
		Commands:    protocol.BuildMCPClientCommands(endpoint, token),
	}, nil
}

// mcpEndpointURL is the address outside clients should use: a running tunnel that forwards to this daemon when there is one, else the listen address (a wildcard bind is shown as loopback, which clients on this machine can always reach).
func (d *Daemon) mcpEndpointURL() (string, string) {
	if d.tunnels != nil {
		for _, st := range d.tunnels.Status() {
			if st.Running && st.PublicURL != "" && d.forwardsToDaemon(st.LocalAddr) {
				return strings.TrimRight(st.PublicURL, "/") + session.KajiMCPPath, protocol.MCPURLSourceTunnel
			}
		}
	}
	return "http://" + loopbackAddr(d.listenAddr) + session.KajiMCPPath, protocol.MCPURLSourceListen
}

// insecureEndpoint reports a plain-http URL whose host is not loopback, where the bearer token would cross the network unencrypted.
func insecureEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	return u.Scheme == "http" && !isLoopbackAlias(u.Hostname())
}
