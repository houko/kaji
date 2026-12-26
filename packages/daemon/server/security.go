//go:build !js

package server

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// DNS-rebinding and cross-site WebSocket protection, ported from Paseo's hostnames.ts and websocket-server.ts (isDaemonOriginAllowed / isWebSocketSameOrigin). Every HTTP route and both WebSocket endpoints pass through securityMiddleware.

// fixedAllowedOrigins are browser origins that may always talk to the daemon: the app's custom schemes and the loopback web UI on the bound port.
func (d *Daemon) fixedAllowedOrigins() []string {
	out := []string{"kaji://app", "paseo://app"}
	if _, port, err := net.SplitHostPort(d.listenAddr); err == nil && port != "" {
		out = append(out, "http://localhost:"+port, "http://127.0.0.1:"+port, "http://[::1]:"+port)
	}
	return out
}

// tunnelHostnames returns public hostnames of running tunnels that forward to this daemon, so requests arriving through them pass the Host allowlist.
func (d *Daemon) tunnelHostnames() []string {
	if d.tunnels == nil {
		return nil
	}
	var out []string
	for _, st := range d.tunnels.Status() {
		if !st.Running || st.PublicURL == "" || !d.forwardsToDaemon(st.LocalAddr) {
			continue
		}
		if u, err := url.Parse(st.PublicURL); err == nil && u.Hostname() != "" {
			out = append(out, strings.ToLower(u.Hostname()))
		}
	}
	return out
}

func (d *Daemon) forwardsToDaemon(localAddr string) bool {
	if localAddr == "" {
		return false
	}
	target := localAddr
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil {
			return false
		}
		target = u.Host
	}
	_, tport, err := net.SplitHostPort(target)
	if err != nil {
		return false
	}
	_, port, err := net.SplitHostPort(d.listenAddr)
	return err == nil && port == tport
}

// hostAllowed applies the configured Host allowlist plus running tunnel hostnames.
func (d *Daemon) hostAllowed(hostHeader string) bool {
	hostname := parseHostnameFromHostHeader(hostHeader)
	if hostname != "" && isDefaultAllowedHostname(hostname) {
		return true
	}
	allowAny, patterns := d.cfgMgr.HostnamePolicy()
	if allowAny {
		return hostHeader != ""
	}
	if hostname == "" {
		return false
	}
	for _, p := range patterns {
		if matchesHostnamePattern(hostname, p) {
			return true
		}
	}
	for _, p := range d.tunnelHostnames() {
		if matchesHostnamePattern(hostname, p) {
			return true
		}
	}
	return false
}

// originAllowed reports whether a browser page at origin may reach the daemon via requestHost.
func (d *Daemon) originAllowed(origin, requestHost string) bool {
	if origin == "kaji://app" || origin == "paseo://app" || isWebSocketSameOrigin(origin, requestHost) {
		return true
	}
	if _, port, err := net.SplitHostPort(d.listenAddr); err == nil && port != "" {
		if hasOriginPrefixPort(origin, "http://localhost:", port) ||
			hasOriginPrefixPort(origin, "http://127.0.0.1:", port) ||
			hasOriginPrefixPort(origin, "http://[::1]:", port) {
			return true
		}
	}
	cors := d.cfgMgr.CORSAllowedOrigins()
	return slices.Contains(cors, "*") || slices.Contains(cors, origin)
}

func hasOriginPrefixPort(origin, prefix, port string) bool {
	return len(origin) == len(prefix)+len(port) && strings.HasPrefix(origin, prefix) && origin[len(prefix):] == port
}

var (
	// Read-only 3-index header slices (cap == len) prevent accidental mutation if callers append.
	corsMethodsHeaderVal     = []string{"GET, POST, DELETE, OPTIONS"}[:1:1]
	corsHeadersHeaderVal     = []string{"Content-Type, Authorization, X-Kaji-Token"}[:1:1]
	corsCredentialsHeaderVal = []string{"true"}[:1:1]
	corsVaryOriginHeaderVal  = []string{"Origin"}[:1:1]
	originKajiAppHeaderVal   = []string{"kaji://app"}[:1:1]
	originPaseoAppHeaderVal  = []string{"paseo://app"}[:1:1]
)

// securityMiddleware rejects requests whose Host header is not allowlisted (DNS rebinding) and requests from browser origins that are not allowed (cross-site WebSocket hijacking and CSRF). Allowed origins receive CORS headers.
func (d *Daemon) securityMiddleware(next http.Handler) http.Handler {
	cachedAddr := d.listenAddr
	cachedHostDefaultAllowed := cachedAddr != "" && isDefaultAllowedHostname(parseHostnameFromHostHeader(cachedAddr))
	var localhostOrigin, ipv4Origin, ipv6Origin string
	var localhostHeader, ipv4Header, ipv6Header []string
	if _, port, err := net.SplitHostPort(cachedAddr); err == nil && port != "" {
		localhostOrigin = "http://localhost:" + port
		ipv4Origin = "http://127.0.0.1:" + port
		ipv6Origin = "http://[::1]:" + port
		localhostHeader = []string{localhostOrigin}[:1:1]
		ipv4Header = []string{ipv4Origin}[:1:1]
		ipv6Header = []string{ipv6Origin}[:1:1]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isWebhookPath(r.URL.Path) {
			// Webhook senders reach the daemon under whatever Host a tunnel or proxy gives it and are no browser page; each delivery is authenticated by its signature instead (handleScheduleWebhook).
			next.ServeHTTP(w, r)
			return
		}
		if !(cachedHostDefaultAllowed && r.Host == cachedAddr) && !d.hostAllowed(r.Host) {
			http.Error(w, "invalid Host header", http.StatusForbidden)
			return
		}
		var origin string
		if vals := r.Header["Origin"]; len(vals) > 0 {
			origin = vals[0]
		}
		if origin != "" {
			var originSlice []string
			allowed := false
			switch origin {
			case "kaji://app":
				allowed, originSlice = true, originKajiAppHeaderVal
			case "paseo://app":
				allowed, originSlice = true, originPaseoAppHeaderVal
			default:
				if d.listenAddr == cachedAddr && localhostOrigin != "" {
					switch origin {
					case localhostOrigin:
						allowed, originSlice = true, localhostHeader
					case ipv4Origin:
						allowed, originSlice = true, ipv4Header
					case ipv6Origin:
						allowed, originSlice = true, ipv6Header
					}
				}
				if !allowed && d.originAllowed(origin, r.Host) {
					allowed = true
				}
			}
			if allowed {
				h := w.Header()
				if originSlice != nil {
					h["Access-Control-Allow-Origin"] = originSlice
				} else {
					h["Access-Control-Allow-Origin"] = []string{origin}
				}
				h["Access-Control-Allow-Methods"] = corsMethodsHeaderVal
				h["Access-Control-Allow-Headers"] = corsHeadersHeaderVal
				h["Access-Control-Allow-Credentials"] = corsCredentialsHeaderVal
				if existing := h["Vary"]; len(existing) == 0 {
					h["Vary"] = corsVaryOriginHeaderVal
				} else {
					h["Vary"] = append(existing, "Origin")
				}
			} else if requiresTrustedOrigin(r) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requiresTrustedOrigin is true for requests a foreign page must never trigger: WebSocket upgrades, preflights, and anything that is not a plain read. Cross-origin GETs stay unreadable to the page because they get no CORS headers.
func requiresTrustedOrigin(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true
	}
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func normalizeHostname(h string) string {
	h = strings.TrimSpace(h)
	for i := 0; i < len(h); i++ {
		if h[i] >= 'A' && h[i] <= 'Z' {
			return strings.ToLower(h)
		}
	}
	return h
}

// parseHostnameFromHostHeader extracts the hostname from a raw Host header ("[::1]:6767", "localhost:6767", "example.com").
func parseHostnameFromHostHeader(hostHeader string) string {
	t := strings.TrimSpace(hostHeader)
	if t == "" {
		return ""
	}
	if strings.HasPrefix(t, "[") {
		end := strings.Index(t, "]")
		if end == -1 {
			return ""
		}
		return normalizeHostname(t[1:end])
	}
	if i := strings.Index(t, ":"); i != -1 {
		return normalizeHostname(t[:i])
	}
	return normalizeHostname(t)
}

func matchesHostnamePattern(hostname, pattern string) bool {
	p := normalizeHostname(pattern)
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, ".") {
		base := p[1:]
		if base == "" {
			return false
		}
		return hostname == base || strings.HasSuffix(hostname, "."+base)
	}
	return hostname == p
}

// isDefaultAllowedHostname mirrors Vite's defaults: localhost, *.localhost, and IP literals.
func isDefaultAllowedHostname(hostname string) bool {
	if hostname == "127.0.0.1" || hostname == "localhost" || hostname == "::1" || strings.HasSuffix(hostname, ".localhost") {
		return true
	}
	_, err := netip.ParseAddr(hostname)
	return err == nil
}

// isHostnameAllowed checks a Host header against the defaults plus extra patterns (".example.com" matches the domain and subdomains).
func isHostnameAllowed(hostHeader string, patterns []string) bool {
	hostname := parseHostnameFromHostHeader(hostHeader)
	if hostname == "" {
		return false
	}
	if isDefaultAllowedHostname(hostname) {
		return true
	}
	for _, p := range patterns {
		if matchesHostnamePattern(hostname, p) {
			return true
		}
	}
	return false
}

// isDaemonOriginAllowed is shared by the WebSocket upgrade and HTTP CORS so a page that can connect can also fetch.
func isDaemonOriginAllowed(origin, requestHost string, allowed []string) bool {
	return slices.Contains(allowed, "*") || slices.Contains(allowed, origin) || isWebSocketSameOrigin(origin, requestHost)
}

// isWebSocketSameOrigin accepts an exact same-origin page, or a loopback page talking to a loopback daemon on the same port (localhost vs 127.0.0.1 aliases).
func isWebSocketSameOrigin(origin, requestHost string) bool {
	if origin == "" || requestHost == "" {
		return false
	}
	var scheme, rest string
	if strings.HasPrefix(origin, "http://") {
		scheme, rest = "http", origin[len("http://"):]
	} else if strings.HasPrefix(origin, "https://") {
		scheme, rest = "https", origin[len("https://"):]
	}
	if scheme != "" {
		if rest == requestHost {
			return true
		}
		// Fast path for standard origins without path/query/userinfo.
		if !strings.ContainsAny(rest, "/?#@") {
			originHost, originPort, ok := parseHostAuthority(rest)
			if !ok {
				return false
			}
			if originPort == "" {
				originPort = defaultPortForScheme(scheme)
			}
			reqHost, reqPort, ok := parseHostAuthority(requestHost)
			if !ok {
				return false
			}
			if reqPort == "" {
				reqPort = defaultPortForScheme(scheme)
			}
			if originPort != reqPort {
				return false
			}
			return isLoopbackAlias(originHost) && isLoopbackAlias(reqHost)
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	originPort := u.Port()
	if originPort == "" {
		originPort = defaultPortForScheme(u.Scheme)
	}
	if originPort == "" {
		return false
	}
	reqHost, reqPort, ok := parseHostAuthority(requestHost)
	if !ok {
		return false
	}
	if reqPort == "" {
		reqPort = defaultPortForScheme(u.Scheme)
	}
	if originPort != reqPort {
		return false
	}
	return isLoopbackAlias(u.Hostname()) && isLoopbackAlias(reqHost)
}

func parseHostAuthority(host string) (hostname, port string, ok bool) {
	t := strings.TrimSpace(host)
	if t == "" {
		return "", "", false
	}
	if strings.HasPrefix(t, "[") {
		end := strings.Index(t, "]")
		if end == -1 {
			return "", "", false
		}
		hostname = normalizeHostname(t[1:end])
		rest := t[end+1:]
		if rest == "" {
			return hostname, "", true
		}
		if !strings.HasPrefix(rest, ":") || len(rest) == 1 {
			return "", "", false
		}
		return hostname, rest[1:], true
	}
	first := strings.Index(t, ":")
	if first == -1 {
		return normalizeHostname(t), "", true
	}
	if strings.Contains(t[first+1:], ":") {
		// Bare IPv6 literal without brackets: no port.
		return normalizeHostname(t), "", true
	}
	hostname, port = normalizeHostname(t[:first]), t[first+1:]
	return hostname, port, hostname != "" && port != ""
}

func defaultPortForScheme(scheme string) string {
	switch scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}

func isLoopbackAlias(hostname string) bool {
	h := normalizeHostname(strings.Trim(hostname, "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if h == "127.0.0.1" || h == "::1" {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.IsLoopback()
}
