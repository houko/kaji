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
	ap, err := netip.ParseAddrPort(address)
	if err != nil || ap.Port() != 6767 || ap.Addr().Zone() != "" || !tsaddr.IsTailscaleIP(ap.Addr()) {
		return netip.AddrPort{}, false
	}
	return ap, true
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
