//go:build !js

package server

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/hub"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// FleetOptions replace the addresses that daemons tell each other. Daemons of a test are all on the loopback interface, which is never shared.
type FleetOptions struct {
	SelfAddresses func(peer protocol.ConnectedHost) []string
	ShareAddress  func(h protocol.ConnectedHost) string
}

// sharesHosts reports whether this daemon exchanges its connected hosts with them.
func (d *Daemon) sharesHosts() bool {
	return !d.opts.StudioPractice && !d.cfgMgr.Config().PrivateHosts
}

func (d *Daemon) newFleet() *hub.Fleet {
	name, _ := os.Hostname()
	cfg := hub.FleetConfig{
		Store: d.store, Links: d.conn.links, ServerID: d.cfgMgr.ServerID(), Name: strings.TrimSuffix(name, ".local"),
		Enabled: d.sharesHosts, SelfAddresses: d.selfAddresses, ShareAddress: shareableAddress, Logger: d.logger(),
	}
	if t := d.opts.Fleet; t != nil {
		cfg.SelfAddresses = func(_ context.Context, peer protocol.ConnectedHost) []string { return t.SelfAddresses(peer) }
		cfg.ShareAddress = func(_ context.Context, h protocol.ConnectedHost) string { return t.ShareAddress(h) }
	}
	return hub.NewFleet(cfg)
}

// shareableAddress returns the URL of h as another computer can use it. A host that needs a credential, or is only reached from this computer, has none.
func shareableAddress(ctx context.Context, h protocol.ConnectedHost) string {
	if h.AuthToken != "" || anytls.IsURI(h.URL) {
		return ""
	}
	if strings.HasPrefix(h.URL, "ssh://") {
		t, err := sshtunnel.ParseURI(h.URL)
		if err != nil || t.IdentityFile != "" {
			return ""
		}
		// An alias of this computer's ssh config means nothing elsewhere.
		if r, err := sshtunnel.Resolve(ctx, t); err == nil {
			t = r
		}
		if onlyHere(t.Host[strings.LastIndexByte(t.Host, '@')+1:]) {
			return ""
		}
		return t.URI()
	}
	u, err := url.Parse(h.URL)
	if err != nil || u.User != nil || u.RawQuery != "" || onlyHere(u.Hostname()) {
		return ""
	}
	return h.URL
}

// onlyHere reports whether host names this computer for itself only.
func onlyHere(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && (addr.Unmap().IsLoopback() || addr.IsUnspecified())
}

// selfAddresses lists the URLs under which peer may reach this daemon. This computer cannot know which of them work from there, so the peer tries them. SSH goes first, because it proves who both sides are.
func (d *Daemon) selfAddresses(ctx context.Context, peer protocol.ConnectedHost) []string {
	host, port, err := net.SplitHostPort(d.listenAddr)
	if err != nil {
		return nil
	}
	listen, err := netip.ParseAddr(host)
	if err != nil && host != "" && host != "localhost" {
		return nil
	}
	everywhere := host == "" || err == nil && listen.IsUnspecified()
	loopback := everywhere || host == "localhost" || listen.IsLoopback()
	daemonPort, _ := strconv.Atoi(port)
	ips := addressesToward(ctx, peer)
	var out []string
	if user := sshtunnel.LocalUser(); loopback && user != "" {
		for _, ip := range ips {
			if acceptsSSH(ctx, ip) {
				out = append(out, sshtunnel.Target{Host: user + "@" + ip.String(), DaemonPort: daemonPort}.URI())
			}
		}
	}
	if !d.cfgMgr.PasswordConfigured() {
		for _, ip := range ips {
			if everywhere || listen.Unmap() == ip {
				out = append(out, "ws://"+net.JoinHostPort(ip.String(), port)+"/ws")
			}
		}
	}
	return out
}

// addressesToward lists the addresses of this computer that may be reachable from peer: those on Tailscale, which work from any network, and the one that packets to the peer leave from.
func addressesToward(ctx context.Context, peer protocol.ConnectedHost) []netip.Addr {
	host := ""
	if strings.HasPrefix(peer.URL, "ssh://") {
		if t, err := sshtunnel.ParseURI(peer.URL); err == nil {
			if r, err := sshtunnel.Resolve(ctx, t); err == nil {
				t = r
			}
			host = t.Host[strings.LastIndexByte(t.Host, '@')+1:]
		}
	} else if u, err := url.Parse(peer.URL); err == nil && !anytls.IsURI(peer.URL) {
		host = u.Hostname()
	}
	if host != "" && onlyHere(host) {
		// Something on this computer forwards to the peer, or it runs here. Neither says how it gets back.
		return nil
	}
	var out []netip.Addr
	add := func(ip net.IP) {
		if a, ok := netip.AddrFromSlice(ip); ok && !a.Unmap().IsLoopback() && !a.IsLinkLocalUnicast() && !slices.Contains(out, a.Unmap()) {
			out = append(out, a.Unmap())
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && tailscaleV4.Contains(ip.Unmap()) {
				add(n.IP)
			}
		}
	}
	if host != "" {
		// Connecting a UDP socket sends nothing; it only picks the route.
		if c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "udp", net.JoinHostPort(host, "9")); err == nil {
			add(c.LocalAddr().(*net.UDPAddr).IP)
			_ = c.Close()
		}
	}
	return out
}

func acceptsSSH(ctx context.Context, ip netip.Addr) bool {
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "22"))
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}
