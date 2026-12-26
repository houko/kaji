package state

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
)

// errForwardOffline is what a page gets while the app is not connected to the computer its server runs on; the app shows the lost connection itself.
var errForwardOffline = errors.New("not connected to the computer")

// loopbackName reports whether host names the device that resolves it. Dev servers also print the unspecified address, which reaches the same one.
func loopbackName(host string) bool {
	if h := strings.ToLower(host); h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func urlPort(u *url.URL) (int, error) {
	if p := u.Port(); p != "" {
		return strconv.Atoi(p)
	}
	switch u.Scheme {
	case "http":
		return 80, nil
	case "https":
		return 443, nil
	}
	return 0, errors.New("no port")
}

// forwardHost is the connected computer when it is not this device, so that its loopback addresses have to be carried there, else "". A web page cannot listen on a port, so the web app loads them as they are.
func (s *AppState) forwardHost() string {
	id := s.ActiveHostID.GetUntracked()
	if runtime.GOOS == "js" {
		return ""
	}
	if id == "local" {
		// The first entry can also be a daemon elsewhere that the app was started with.
		if u, err := url.Parse(s.opts.DaemonURL); s.opts.DaemonURL == "" || err == nil && loopbackName(u.Hostname()) {
			return ""
		}
	}
	return id
}

// browserForward listens on one port of this device's loopback address and carries each connection to one port of a computer, over the network tunnel of the app's connection to it.
type browserForward struct {
	app    *AppState
	host   string // the computer's host entry ID
	dest   string // the server's address as the computer sees it
	port   int
	local  int
	ctx    context.Context
	cancel context.CancelFunc

	listener net.Listener // UI goroutine

	tunnelMu sync.Mutex
	tunnel   *client.NetTunnel
	owner    *client.Client // the connection tunnel was opened on

	failMu sync.Mutex
	failed string // the failure shown last, so a page that keeps trying says it once
}

// shownForward is a tab's use of a forward and the address it shows for it.
type shownForward struct {
	*browserForward
	address string // host[:port]
}

func openBrowserForward(s *AppState, host, dest string, port int) (*browserForward, error) {
	ln, err := listenLoopback(port)
	if err != nil {
		return nil, err
	}
	f := &browserForward{app: s, host: host, dest: dest, port: port, local: ln.Addr().(*net.TCPAddr).Port, listener: ln}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	go f.serve(ln)
	return f, nil
}

// listenLoopback listens on port, which keeps the page's origin and its absolute addresses right, or on a free one when this device uses it or keeps it from apps. A server that listens on every address does not stop another from taking the loopback one, so it asks first whether anything answers there.
func listenLoopback(port int) (net.Listener, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if c, err := net.DialTimeout("tcp4", addr, 50*time.Millisecond); err == nil {
		_ = c.Close()
	} else if ln, err := net.Listen("tcp4", addr); err == nil {
		return ln, nil
	}
	return net.Listen("tcp4", "127.0.0.1:0")
}

func (f *browserForward) serve(ln net.Listener) {
	_ = client.Forward(f.ctx, ln, f.dial, f.report)
}

// relisten opens the listener again on its port and reports whether it could. iOS takes a suspended app's listening sockets.
func (f *browserForward) relisten() bool {
	_ = f.listener.Close()
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(f.local)))
	if err != nil {
		return false
	}
	f.listener = ln
	go f.serve(ln)
	return true
}

// close frees the port at once and ends the connections and the tunnel.
func (f *browserForward) close() {
	_ = f.listener.Close()
	f.cancel()
}

func (f *browserForward) dial(ctx context.Context) (net.Conn, error) {
	for again := false; ; again = true {
		nt, err := f.open(ctx)
		if err != nil {
			return nil, err
		}
		conn, err := nt.Dial(ctx, f.dest, f.port)
		if err == nil {
			f.failMu.Lock()
			f.failed = ""
			f.failMu.Unlock()
			return conn, nil
		}
		select {
		case <-nt.Done():
			// The computer closes a tunnel nobody used for a while, which the first connection after that finds out.
			if !again {
				continue
			}
		default:
		}
		return nil, err
	}
}

// connection waits for the app's connection to the forward's computer, which is still being made when the app has just switched to it. It never answers with one to another computer.
func (f *browserForward) connection(ctx context.Context) (*client.Client, error) {
	for {
		f.app.mu.Lock()
		cl, host := f.app.client, f.app.clientHostID
		f.app.mu.Unlock()
		if cl != nil && host == f.host {
			return cl, nil
		}
		select {
		case <-ctx.Done():
			return nil, errForwardOffline
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// open is the tunnel to the forward's computer, opened anew when it closed or the app connected again.
func (f *browserForward) open(ctx context.Context) (*client.NetTunnel, error) {
	cl, err := f.connection(ctx)
	if err != nil {
		return nil, err
	}
	f.tunnelMu.Lock()
	defer f.tunnelMu.Unlock()
	if f.tunnel != nil {
		select {
		case <-f.tunnel.Done():
		default:
			if f.owner == cl {
				return f.tunnel, nil
			}
			go f.tunnel.Close()
		}
		f.tunnel = nil
	}
	nt, err := cl.OpenNetTunnel(ctx)
	if err != nil {
		return nil, err
	}
	f.tunnel, f.owner = nt, cl
	context.AfterFunc(f.ctx, func() { _ = nt.Close() })
	return nt, nil
}

func (f *browserForward) report(err error) {
	if errors.Is(err, errForwardOffline) {
		return
	}
	f.failMu.Lock()
	known := f.failed == err.Error()
	f.failed = err.Error()
	f.failMu.Unlock()
	if known {
		return
	}
	s := f.app
	s.Scope.Post(func() {
		if f.ctx.Err() != nil {
			return
		}
		name := s.dialed.GetUntracked().Name
		// The daemon answers so to a device that may not open tunnels, whose access only the computer can change.
		if strings.HasPrefix(err.Error(), "permission denied") {
			s.NotifyError(locales.BrowserForwardDenied(s.Scope, name, locales.AccessPresetOwner(s.Scope)))
			return
		}
		s.NotifyError(locales.BrowserForwardFailed(s.Scope, strconv.Itoa(f.port), name, err.Error()))
	})
}

// watch closes the forwards with the app and on a change of computer.
func (b *BrowserState) watch(cx *core.Scope) {
	cx.Cleanup(func() {
		for id := range b.forwards {
			b.dropForwards(id)
		}
	})
	b.followUses(cx)
	b.followSight(cx)
	cx.Effect(func() {
		host := b.app.ActiveHostID.Get()
		cx.Untrack(func() { b.hostChanged(host) })
	})
	if runtime.GOOS != "ios" {
		return
	}
	away := false
	cx.Effect(func() {
		background := cx.Env().Lifecycle() == core.LifecycleBackground
		if away && !background {
			b.relisten()
		}
		away = background
	})
}

// relisten opens every forward's listener again. The tabs of one whose port was taken meanwhile load through another port.
func (b *BrowserState) relisten() {
	open := map[*browserForward]bool{}
	var lost []string
	for id, list := range b.forwards {
		for _, f := range list {
			if _, tried := open[f.browserForward]; !tried {
				open[f.browserForward] = f.relisten()
			}
		}
		if slices.ContainsFunc(list, func(f shownForward) bool { return !open[f.browserForward] }) {
			lost = append(lost, id)
		}
	}
	for _, id := range lost {
		b.dropForwards(id)
	}
	for _, id := range lost {
		if t, ok := b.Tab(id); ok {
			b.load(id, t.URL)
		}
	}
}

// hostChanged closes what leads to the computer the app left and takes its pages down, as one that still ran would reach a port of the same number on the next computer. They load again once the app is back.
func (b *BrowserState) hostChanged(host string) {
	if b.host != "" && b.host != host {
		// The address opened last would otherwise open on the next computer with its first workspace.
		if u, err := url.Parse(b.app.BrowserURL.GetUntracked()); err == nil && loopbackName(u.Hostname()) {
			b.app.BrowserURL.Set("")
		}
	}
	b.host = host
	for _, t := range b.Tabs.GetUntracked() {
		switch {
		case t.HostID == "":
		case t.HostID != host && !t.Away:
			b.dropForwards(t.ID)
			b.refStore.Clear(t.ID)
			b.updateTab(t.ID, func(t *BrowserTab) { t.Away, t.SourceURL, t.Loading, t.Failed = true, "", false, "" })
		case t.HostID == host && t.Away:
			b.load(t.ID, t.URL)
		}
	}
}

// load points a tab at rawURL: its web view gets the address that reaches it from this device, which for a loopback address of another computer is a forward's.
func (b *BrowserState) load(id, rawURL string) {
	src, host := b.source(id, rawURL)
	b.updateTab(id, func(t *BrowserTab) {
		t.URL, t.SourceURL, t.Loading, t.Failed, t.Away = rawURL, src, src != "", "", false
		if host != "" {
			t.HostID = host
		}
	})
}

// source is the address a tab's web view loads for rawURL, and the computer that serves it when it goes through a forward.
func (b *BrowserState) source(id, rawURL string) (src, host string) {
	host = b.app.forwardHost()
	if host == "" {
		return rawURL, ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || !loopbackName(u.Hostname()) {
		return rawURL, ""
	}
	port, err := urlPort(u)
	if err != nil {
		return rawURL, ""
	}
	name := strings.ToLower(u.Hostname())
	// The lists of ports write every server as 127.0.0.1, and one on ::1 alone only answers to the name.
	dest := "localhost"
	if ip, err := netip.ParseAddr(name); err == nil && ip.IsLoopback() && name != "127.0.0.1" {
		dest = name
	}
	f, err := b.forward(id, host, dest, port, u.Host)
	if err != nil {
		b.app.NotifyError(locales.BrowserForwardFailed(b.app.Scope, strconv.Itoa(port), b.app.dialed.GetUntracked().Name, err.Error()))
		return "", host
	}
	// localhost can also be ::1, where this device may run a server of its own. A name under localhost stays, as servers tell sites apart by it.
	if !strings.HasSuffix(name, ".localhost") {
		name = "127.0.0.1"
	}
	u.Host = net.JoinHostPort(name, strconv.Itoa(f.local))
	return u.String(), host
}

// forward is the forward to a computer's port, opened when no tab has it yet, and keeps it for the tab.
func (b *BrowserState) forward(id, host, dest string, port int, address string) (*browserForward, error) {
	same := func(f shownForward) bool { return f.host == host && f.dest == dest && f.port == port }
	if i := slices.IndexFunc(b.forwards[id], same); i >= 0 {
		b.forwards[id][i].address = address
		return b.forwards[id][i].browserForward, nil
	}
	var f *browserForward
	for _, list := range b.forwards {
		if i := slices.IndexFunc(list, same); i >= 0 {
			f = list[i].browserForward
		}
	}
	if f == nil {
		var err error
		if f, err = openBrowserForward(b.app, host, dest, port); err != nil {
			return nil, err
		}
	}
	b.forwards[id] = append(b.forwards[id], shownForward{f, address})
	return f, nil
}

// dropForwards ends a tab's use of its forwards and closes those no other tab uses. A tab keeps them until it closes, as its history leads back to them.
func (b *BrowserState) dropForwards(id string) {
	gone := b.forwards[id]
	delete(b.forwards, id)
	for _, f := range gone {
		used := false
		for _, list := range b.forwards {
			used = used || slices.ContainsFunc(list, func(o shownForward) bool { return o.browserForward == f.browserForward })
		}
		if !used {
			f.close()
		}
	}
}

// PageURL is the address, as the computer knows it, of a page that a tab's web view reports.
func (b *BrowserState) PageURL(id, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || !loopbackName(u.Hostname()) {
		return rawURL
	}
	port, err := urlPort(u)
	if err != nil {
		return rawURL
	}
	for _, f := range b.forwards[id] {
		if f.local == port {
			u.Host = f.address
			return u.String()
		}
	}
	return rawURL
}
