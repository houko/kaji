//go:build !js

// Package tailnet keeps a Kaji-only network identity independent of the system VPN.
package tailnet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"tailscale.com/atomicfile"
	"tailscale.com/ipn"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
)

const Supported = true

type preferences struct {
	Enabled    bool   `json:"enabled"`
	ControlURL string `json:"controlUrl,omitempty"`
}

// Node owns one identity. Host and controller use separate directories even on the same computer.
type Node struct {
	mu        sync.Mutex
	dir, name string
	handler   http.Handler
	prefs     preferences
	server    *tsnet.Server
	cancel    context.CancelFunc
	closed    bool
	initErr   error
}

func New(dir, name string, handler http.Handler) *Node {
	n := &Node{dir: dir, name: name, handler: handler}
	if dir == "" {
		n.initErr = errors.New("no private data directory for Tailscale")
		return n
	}
	data, err := os.ReadFile(n.path())
	if err == nil {
		err = json.Unmarshal(data, &n.prefs)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		n.initErr = err
	}
	return n
}

func (n *Node) path() string { return filepath.Join(n.dir, "preferences.json") }

func (n *Node) saveLocked(p preferences) error {
	if err := os.MkdirAll(n.dir, 0700); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := atomicfile.WriteFile(n.path(), data, 0600); err != nil {
		return err
	}
	n.prefs = p
	return nil
}

// Resume starts only a previously enabled node. A fresh install must choose its control server before contacting one.
func (n *Node) Resume() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return net.ErrClosed
	}
	if n.initErr != nil {
		return n.initErr
	}
	if !n.prefs.Enabled || n.server != nil {
		return nil
	}
	return n.startLocked()
}

func validControl(raw string) bool {
	if raw == "" {
		return true
	}
	isHTTPS := false
	var rest string
	if strings.HasPrefix(raw, "https://") {
		isHTTPS = true
		rest = raw[len("https://"):]
	} else if strings.HasPrefix(raw, "http://") {
		rest = raw[len("http://"):]
	} else {
		return false
	}
	// Fast path for clean ASCII URLs with no userinfo, query, fragment, escapes, or control bytes.
	authEnd := len(rest)
	fallback := false
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c <= 0x20 || c >= 0x7f || c == '\\' || c == '%' {
			fallback = true
			break
		}
		if c == '?' || c == '#' {
			return false
		}
		if authEnd == len(rest) {
			if c == '/' {
				authEnd = i
				continue
			}
			if c == '@' {
				return false
			}
		}
	}
	if !fallback {
		authority := rest[:authEnd]
		var host string
		if len(authority) > 0 && authority[0] == '[' {
			closeIdx := strings.IndexByte(authority, ']')
			if closeIdx < 0 {
				return false
			}
			host = authority[1:closeIdx]
			tail := authority[closeIdx+1:]
			if tail != "" {
				if tail[0] != ':' || !allDigits(tail[1:]) {
					return false
				}
			}
		} else if colon := strings.IndexByte(authority, ':'); colon >= 0 {
			host = authority[:colon]
			if !allDigits(authority[colon+1:]) {
				return false
			}
		} else {
			host = authority
		}
		if host == "" {
			return false
		}
		if isHTTPS {
			return true
		}
		if host == "localhost" || host == "::1" {
			return true
		}
		// Only IP literals (127.x.x.x or IPv6 with ':') can be loopback; skip netip.ParseAddr
		// for ordinary hostnames to avoid allocating a parseAddrError on rejection.
		if !strings.HasPrefix(host, "127.") && strings.IndexByte(host, ':') < 0 {
			return false
		}
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.IsLoopback()
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	if host == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (n *Node) startLocked() error {
	if !validControl(n.prefs.ControlURL) {
		return errors.New("invalid Tailscale control URL")
	}
	dir := filepath.Join(n.dir, "identity")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Never forward environment credentials intended for another tsnet instance to the selected Headscale server.
	for _, key := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_ID_TOKEN"} {
		if os.Getenv(key) != "" {
			return fmt.Errorf("unset %s before using interactive Tailscale login", key)
		}
	}
	control := n.prefs.ControlURL
	if control == "" {
		control = ipn.DefaultControlURL
	}
	s := &tsnet.Server{Dir: dir, Hostname: n.name, ControlURL: control, UserLogf: logger.Discard, Logf: logger.Discard}
	if err := s.Start(); err != nil {
		return fmt.Errorf("start Tailscale: %w", err)
	}
	if n.handler != nil {
		ln, err := s.Listen("tcp", ":6767")
		if err != nil {
			_ = s.Close()
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		n.cancel = cancel
		srv := &http.Server{Handler: n.handler, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
		go srv.Serve(ln)
	}
	n.server = s
	return nil
}

func (n *Node) stopLocked() {
	if n.cancel != nil {
		n.cancel()
		n.cancel = nil
	}
	if n.server != nil {
		_ = n.server.Close()
		n.server = nil
	}
}

func (n *Node) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	n.stopLocked()
}

func (n *Node) Manage(ctx context.Context, req protocol.TailnetRequest) (protocol.TailnetStatus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var st protocol.TailnetStatus
	if n.closed {
		return st, net.ErrClosed
	}
	if n.initErr != nil {
		return st, n.initErr
	}
	switch req.Action {
	case "status":
	case "login":
		control := strings.TrimRight(strings.TrimSpace(req.ControlURL), "/")
		if !validControl(control) {
			return st, errors.New("use an HTTPS Headscale URL")
		}
		if (n.server != nil || n.prefs.Enabled) && control != n.prefs.ControlURL {
			return st, errors.New("sign out before changing control servers")
		}
		if n.server == nil {
			old := n.prefs
			n.prefs = preferences{Enabled: true, ControlURL: control}
			if err := n.startLocked(); err != nil {
				n.prefs = old
				return st, err
			}
			if err := n.saveLocked(n.prefs); err != nil {
				n.stopLocked()
				n.prefs = old
				return st, err
			}
		} else {
			lc, err := n.server.LocalClient()
			if err != nil {
				return st, err
			}
			status, err := lc.StatusWithoutPeers(ctx)
			if err != nil {
				return st, err
			}
			if status.BackendState == "NeedsLogin" && status.AuthURL == "" {
				if err := lc.StartLoginInteractive(ctx); err != nil {
					return st, err
				}
			}
		}
	case "logout":
		if n.server != nil {
			lc, err := n.server.LocalClient()
			if err != nil {
				return st, err
			}
			if err := lc.Logout(ctx); err != nil {
				return st, err
			}
		}
		if err := n.saveLocked(preferences{}); err != nil {
			return st, err
		}
		n.stopLocked()
	default:
		return st, errors.New("unknown Tailscale action")
	}
	st.ControlURL = n.prefs.ControlURL
	if n.server == nil {
		st.State = "Off"
		return st, nil
	}
	lc, err := n.server.LocalClient()
	if err != nil {
		return st, err
	}
	status, err := lc.StatusWithoutPeers(ctx)
	if err != nil {
		return st, err
	}
	st.State = status.BackendState
	if u, err := url.Parse(status.AuthURL); err == nil && u.User == nil && u.Hostname() != "" && (u.Scheme == "https" || u.Scheme == "http" && u.Host == strings.TrimPrefix(st.ControlURL, "http://")) {
		st.AuthURL = status.AuthURL
	}
	if st.State == "Running" {
		for _, ip := range status.TailscaleIPs {
			if ip.Is4() || st.IP == "" {
				st.IP = ip.String()
			}
		}
	}
	return st, nil
}

// ValidEndpoint accepts only a canonical, IP-literal Kaji listener. A pairing code cannot select a proxy, DNS name, subnet route or another service.
func ValidEndpoint(raw string) bool {
	const prefix = "ws://"
	const suffix = "/relay/ws"
	if len(raw) <= len(prefix)+len(suffix) || !strings.HasPrefix(raw, prefix) || !strings.HasSuffix(raw, suffix) {
		return false
	}
	_, ok := parseValidAddress(raw[len(prefix) : len(raw)-len(suffix)])
	return ok
}

func parseValidAddress(address string) (netip.AddrPort, bool) {
	if !strings.HasSuffix(address, ":6767") {
		return netip.AddrPort{}, false
	}
	host := address[:len(address)-len(":6767")]
	if len(host) >= 7 && len(host) <= 15 && host[0] != '[' {
		// Fast path for canonical Tailscale IPv4 CGNAT (100.64.0.0/10 minus ChromeOSVM 100.115.92.0/23).
		if !strings.HasPrefix(host, "100.") {
			return netip.AddrPort{}, false
		}
		if o1, o2, o3, ok := parseThreeOctets(host[4:]); ok {
			if o1 >= 64 && o1 <= 127 && !(o1 == 115 && (o2 == 92 || o2 == 93)) {
				return netip.AddrPortFrom(netip.AddrFrom4([4]byte{100, o1, o2, o3}), 6767), true
			}
			return netip.AddrPort{}, false
		}
		return netip.AddrPort{}, false
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil || ap.Port() != 6767 || ap.Addr().Zone() != "" || !tsaddr.IsTailscaleIP(ap.Addr()) {
		return netip.AddrPort{}, false
	}
	return ap, true
}

func parseThreeOctets(s string) (byte, byte, byte, bool) {
	var octets [3]byte
	idx := 0
	for k := range 3 {
		if idx >= len(s) {
			return 0, 0, 0, false
		}
		start := idx
		v := 0
		for idx < len(s) && s[idx] != '.' {
			c := s[idx]
			if c < '0' || c > '9' {
				return 0, 0, 0, false
			}
			v = v*10 + int(c-'0')
			if v > 255 {
				return 0, 0, 0, false
			}
			idx++
		}
		digits := idx - start
		if digits == 0 || (digits > 1 && s[start] == '0') {
			return 0, 0, 0, false
		}
		octets[k] = byte(v)
		if k < 2 {
			if idx >= len(s) || s[idx] != '.' {
				return 0, 0, 0, false
			}
			idx++
		} else if idx != len(s) {
			return 0, 0, 0, false
		}
	}
	return octets[0], octets[1], octets[2], true
}

// Dial is never allowed to escape to an ordinary system connection.
func (n *Node) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	target, ok := parseValidAddress(address)
	if network != "tcp" || !ok {
		return nil, errors.New("invalid Kaji Tailscale destination")
	}
	n.mu.Lock()
	s := n.server
	n.mu.Unlock()
	if s == nil {
		return nil, errors.New("sign in to Tailscale on this device")
	}
	// tsnet can use an OS dialer for destinations outside its peer map. A CGNAT address alone does not prove membership.
	lc, err := s.LocalClient()
	if err != nil {
		return nil, err
	}
	who, err := lc.WhoIs(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("resolve Kaji peer on this tailnet: %w", err)
	}
	if who != nil && who.Node != nil {
		for _, p := range who.Node.Addresses {
			if p.Addr() == target.Addr() && p.IsSingleIP() {
				return s.Dial(ctx, network, address)
			}
		}
	}
	return nil, errors.New("destination is not a Tailscale device address")
}
