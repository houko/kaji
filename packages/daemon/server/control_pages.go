//go:build !js

package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The control and status pages, and the ways to reach them. They are on the daemon's own port, and on control_center.listen for the phone on the LAN or the tailnet: opening the daemon's own port to a network would open the whole daemon, which without a password makes everyone its owner.

//go:embed page.css
var pageCSS []byte

//go:embed page.js
var pageJS []byte

//go:embed control.html
var controlHTML []byte

var controlPage = newWebPage(controlHTML)

const (
	// controlDataMaxAge is how long an answer serves everyone who asks, as fleetMaxAge does.
	controlDataMaxAge = 2 * time.Second
	// tailnetStatusTimeout bounds what the embedded Tailscale node may take to name its address.
	tailnetStatusTimeout = 2 * time.Second
	// maxControlLinkName bounds the name of a link, in bytes.
	maxControlLinkName = 100
)

var (
	errPageToken    = errors.New("open this page with a link from `kaji control link`")
	errPageNotReady = errors.New("the daemon is starting")
)

// webPage is a page with its style and script inlined, and the policy that lets nothing else run.
type webPage struct {
	html []byte
	csp  string
}

func newWebPage(html []byte) webPage {
	html = bytes.Replace(html, []byte("/*page.css*/"), pageCSS, 1)
	html = bytes.Replace(html, []byte("/*page.js*/"), pageJS, 1)
	hash := func(tag string) string {
		_, rest, _ := bytes.Cut(html, []byte("<"+tag+">"))
		body, _, _ := bytes.Cut(rest, []byte("</"+tag+">"))
		sum := sha256.Sum256(body)
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return webPage{html: html, csp: "default-src 'none'; style-src " + hash("style") + "; script-src " + hash("script") + "; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"}
}

// ServeHTTP serves the page, which holds no data and so needs no sign-in.
func (p webPage) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Security-Policy", p.csp)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(p.html)
}

// handlePages adds the pages to mux. exposed says that a network reaches them, so every reader needs a token.
func (d *Daemon) handlePages(mux *http.ServeMux, exposed bool) {
	mux.HandleFunc("GET "+protocol.FleetPath, d.handleFleetPage)
	mux.HandleFunc("GET "+protocol.FleetPath+"/{file}", d.handleFleetFile)
	mux.Handle("GET "+protocol.ControlPath, controlPage)
	mux.Handle("GET "+protocol.FleetDataPath, d.pageData(exposed, func(ctx context.Context) (any, error) { return d.fleetStatus(ctx) }))
	mux.Handle("GET "+protocol.ControlDataPath, d.pageData(exposed, func(ctx context.Context) (any, error) { return d.pages.controlStatus(ctx) }))
}

// pageData serves what read returns to those who may see it. Failed attempts are throttled per address; asking without a token is how a page finds out that it needs one.
func (d *Daemon) pageData(exposed bool, read func(context.Context) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		now, host := time.Now(), remoteHost(r)
		if isForwarded(r) {
			// Everyone behind a proxy shares its address; their failures must not lock out this computer.
			host += " (forwarded)"
		}
		if d.pages.failures.blocked(host, now) {
			http.Error(w, "too many failed authentication attempts", http.StatusTooManyRequests)
			return
		}
		if err := d.admitPageReader(r, exposed, now); err != nil {
			if bearerToken(r) != "" {
				d.pages.failures.fail(host, now)
				d.logger().Warn("control page: authentication failed", "remote", host)
			}
			if exposed {
				// The page then does not send a password, which is not accepted here.
				w.Header().Set("Kaji-Sign-In", "link")
			}
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		data, err := read(r.Context())
		switch {
		case errors.Is(err, errNoControlCenter):
			http.Error(w, err.Error(), http.StatusConflict)
			return
		case err != nil:
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(data)
	})
}

// admitPageReader lets in a link or a paired device that may read the daemon's state. On the daemon's own port the rules of a client's hello apply as well.
func (d *Daemon) admitPageReader(r *http.Request, exposed bool, now time.Time) error {
	token := bearerToken(r)
	if strings.HasPrefix(token, webTokenPrefix) || strings.HasPrefix(token, deviceTokenPrefix) {
		p, ok := d.principalForBearer(token, now)
		if !ok || !slices.Contains(p.Permissions, protocol.PermDaemonRead) {
			return errUnknownDevice
		}
		return nil
	}
	// Reading a page must not use up an invitation, and being on the tailnet is no credential.
	if exposed || strings.HasPrefix(token, invitationTokenPrefix) || connMetaFor(r.RemoteAddr).needsPairing() {
		return errPageToken
	}
	if !d.cfgMgr.PasswordConfigured() && !isLocalRequest(r) {
		return errPageToken
	}
	_, err := d.admit(token, protocol.ClientBrowser, isLocalRequest(r))
	return err
}

// controlPagesServer opens control_center.listen and answers for both pages.
type controlPagesServer struct {
	d        *Daemon
	failures authFailureLimiter

	mu sync.Mutex
	// ready is set once the daemon can answer, and closed for good when it stops.
	ready, closed bool
	addr          string // as configured
	ln            net.Listener
	srv           *http.Server
	err           error

	dataMu sync.Mutex
	data   controlPageData
	dataAt time.Time
}

func newControlPagesServer(d *Daemon) *controlPagesServer { return &controlPagesServer{d: d} }

func (s *controlPagesServer) start() {
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	s.sync()
}

func (s *controlPagesServer) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.stopLocked()
}

func (s *controlPagesServer) stopLocked() {
	if s.srv != nil {
		_ = s.srv.Close()
	}
	s.srv, s.ln, s.err = nil, nil, nil
}

// sync opens the configured address. It is called again and again, because the config can change, a daemon being replaced still holds the port, and a Tailscale address may come up after the daemon.
func (s *controlPagesServer) sync() {
	addr := s.d.cfgMgr.Config().ControlCenter.Listen
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready || s.closed || s.d.opts.StudioPractice {
		return
	}
	if addr != s.addr {
		s.stopLocked()
		s.addr = addr
	}
	if addr == "" || s.ln != nil {
		return
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if s.err == nil || s.err.Error() != err.Error() {
			s.d.logger().Warn("control pages: listen failed; trying again", "addr", addr, "error", err)
		}
		s.err = err
		return
	}
	s.err, s.ln = nil, ln
	s.srv = &http.Server{Handler: s.handler(!isLoopbackAddr(ln.Addr())), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	go func(srv *http.Server) { _ = srv.Serve(ln) }(s.srv)
	s.d.logger().Info("control pages listening", "addr", ln.Addr().String())
}

// handler serves the pages and nothing else of the daemon. An exposed one takes any Host header, such as a MagicDNS name: a page that rebinds its name to this address has no token. On loopback being here can be enough, so the Host is checked.
func (s *controlPagesServer) handler(exposed bool) http.Handler {
	mux := http.NewServeMux()
	s.d.handlePages(mux, exposed)
	mux.Handle("GET /{$}", http.RedirectHandler(protocol.ControlPath, http.StatusFound))
	if exposed {
		return mux
	}
	return s.d.securityMiddleware(mux)
}

// tailnetHandler serves the pages on the daemon's own Tailscale node while control_center.listen covers every address.
func (s *controlPagesServer) tailnetHandler() http.Handler {
	pages := s.handler(true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		open := s.ln != nil && isWildcardAddr(s.ln.Addr().String())
		s.mu.Unlock()
		if !open {
			http.NotFound(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
}

// controlPageTasks is how many records of the task ledger the page shows.
const controlPageTasks = 100

// controlPageData is what the control page shows.
type controlPageData struct {
	protocol.ControlStatus
	Ledger []protocol.TaskRecord `json:"ledger"`
}

// pageTasks are the last changed records of the task ledger, without what a session was told and where it works: that stays off the network.
func (l *taskLedger) pageTasks() ([]protocol.TaskRecord, error) {
	res, err := l.list(protocol.TaskListRequest{Limit: controlPageTasks})
	for i := range res.Tasks {
		r := &res.Tasks[i]
		r.Prompt, r.Worktree, r.Failure, r.Checkpoint = "", "", "", ""
		if r.Progress != nil {
			r.Progress.Step = ""
		}
		if r.Acceptance != nil {
			r.Acceptance.Note = ""
		}
		for n := range r.Needs {
			r.Needs[n].Text = ""
		}
	}
	return res.Tasks, err
}

// controlStatus is the state of the control center for the page.
func (s *controlPagesServer) controlStatus(ctx context.Context) (controlPageData, error) {
	if !s.d.control.config().Enabled {
		return controlPageData{}, errNoControlCenter
	}
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	if time.Since(s.dataAt) >= controlDataMaxAge {
		// The answer is for everyone who waits, so it does not end with the request that asked first.
		ledger, err := s.d.tasks.pageTasks()
		if err != nil {
			return controlPageData{}, err
		}
		s.data = controlPageData{s.d.control.status(context.WithoutCancel(ctx)), ledger}
		for i, h := range s.data.Hosts {
			// The page needs to know what is short and how much; the processes and disks behind it stay off the network.
			for n := range h.Sessions {
				h.Sessions[n].Requests = nil
			}
			if h.Load != nil {
				load := &protocol.HookHost{Level: h.Load.Level}
				if p := h.Load.Pressure; p != nil {
					load.Pressure = &protocol.HostPressure{Kind: p.Kind, Severity: p.Severity, Since: p.Since}
				}
				s.data.Hosts[i].Load = load
			}
		}
		for i, n := range s.data.NeedsInput {
			// Nor what a session wants to run.
			s.data.NeedsInput[i].Needs = slices.DeleteFunc(n.Needs, func(n protocol.ControlNeed) bool { return n.RequestID != "" })
		}
		s.dataAt = time.Now()
	}
	return s.data, nil
}

// controlPages says where the pages can be opened.
func (d *Daemon) controlPages(ctx context.Context) protocol.ControlPages {
	s := d.pages
	// A changed config counts at once for whoever asks.
	s.sync()
	s.mu.Lock()
	out := protocol.ControlPages{Listen: s.addr}
	listen := ""
	switch {
	case s.err != nil:
		out.Error = s.err.Error()
	case s.ln != nil:
		listen = s.ln.Addr().String()
	case s.addr != "":
		out.Error = errPageNotReady.Error()
	}
	s.mu.Unlock()
	if listen != "" {
		out.URLs = pageURLs(listen)
		if d.conn.tailnet != nil && isWildcardAddr(listen) {
			ctx, cancel := context.WithTimeout(ctx, tailnetStatusTimeout)
			defer cancel()
			if st, err := d.conn.tailnet.Manage(ctx, protocol.TailnetRequest{Action: "status"}); err == nil && st.IP != "" {
				out.URLs = append(out.URLs, protocol.ControlPageURL{URL: pageURL(st.IP, tailnetPort), Network: protocol.PageNetworkTailscale})
			}
		}
	} else {
		out.URLs = pageURLs(d.listenAddr)
	}
	slices.SortStableFunc(out.URLs, func(a, b protocol.ControlPageURL) int {
		return cmp.Compare(slices.Index(pageNetworks, a.Network), slices.Index(pageNetworks, b.Network))
	})
	return out
}

// createControlLink creates the credential of a link. Its issuer has to hold the one permission that it grants.
func (d *Daemon) createControlLink(ctx context.Context, issuerPerms sessionPermissions, issuer string, req protocol.CreateControlLinkRequest) (protocol.CreateControlLinkResponse, error) {
	var res protocol.CreateControlLinkResponse
	perms := []protocol.DaemonPermission{protocol.PermDaemonRead}
	if !issuerPerms.covers(perms) {
		return res, errors.New("cannot grant permissions this session does not hold")
	}
	days := cmp.Or(req.ExpiresInDays, protocol.DefaultControlLinkDays)
	if days < 1 || days > protocol.MaxControlLinkDays {
		return res, fmt.Errorf("a link lasts from 1 to %d days", protocol.MaxControlLinkDays)
	}
	name := cmp.Or(strings.TrimSpace(req.Name), "Control page")
	if len(name) > maxControlLinkName {
		return res, fmt.Errorf("the name is longer than %d bytes", maxControlLinkName)
	}
	token, err := randomToken(webTokenPrefix)
	if err != nil {
		return res, err
	}
	now := time.Now().UTC()
	expires := now.AddDate(0, 0, days)
	p := protocol.AccessPrincipal{ID: "pr-" + uuid.NewString()[:8], Name: name, Permissions: perms, CreatedAt: now, InvitedBy: issuer, ClientType: protocol.ClientBrowser, Kind: protocol.PrincipalKindWebLink, ExpiresAt: &expires}
	if err := d.store.CreatePrincipal(p, token); err != nil {
		return res, err
	}
	return protocol.CreateControlLinkResponse{Principal: p, Token: token, Pages: d.controlPages(ctx)}, nil
}

// pageNetworks is the order in which addresses are offered: the encrypted ones first.
var pageNetworks = []string{protocol.PageNetworkTailscale, protocol.PageNetworkLAN, protocol.PageNetworkPublic, protocol.PageNetworkLocal}

// tailnetPort is the port of the daemon's own Tailscale node (packages/relay/tailnet).
const tailnetPort = "6767"

func pageURL(host, port string) string {
	return "http://" + net.JoinHostPort(host, port) + protocol.ControlPath
}

func isWildcardAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return host == "" || err == nil && ip.IsUnspecified()
}

func isLoopbackAddr(addr net.Addr) bool {
	tcp, ok := addr.(*net.TCPAddr)
	return ok && tcp.IP.IsLoopback()
}

// pageURLs lists the URLs of a listener at addr.
func pageURLs(addr string) []protocol.ControlPageURL {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	if !isWildcardAddr(addr) {
		ip, err := netip.ParseAddr(host)
		if err != nil {
			// A name, which only the daemon's own address can be.
			ip = netip.IPv6Loopback()
		}
		return []protocol.ControlPageURL{{URL: pageURL(host, port), Network: networkOf(ip)}}
	}
	v4Only := host == "0.0.0.0"
	var urls []protocol.ControlPageURL
	for _, ip := range deviceAddrs(v4Only) {
		urls = append(urls, protocol.ControlPageURL{URL: pageURL(ip.String(), port), Network: networkOf(ip)})
	}
	if len(urls) == 0 {
		urls = append(urls, protocol.ControlPageURL{URL: pageURL("127.0.0.1", port), Network: protocol.PageNetworkLocal})
	}
	return urls
}

func networkOf(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return protocol.PageNetworkLocal
	case tailscaleV4.Contains(ip) || tailscaleV6.Contains(ip):
		return protocol.PageNetworkTailscale
	case ip.IsPrivate() || ip.IsLinkLocalUnicast():
		return protocol.PageNetworkLAN
	}
	return protocol.PageNetworkPublic
}

// virtualInterfaces are the prefixes of networks between this computer and its own containers and virtual machines.
var virtualInterfaces = []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "podman", "vmnet", "vboxnet", "bridge"}

// deviceAddrs lists the addresses other devices can use. IPv6 ones are listed only without an IPv4 one: they are hard to type, and every such device can use the other.
func deviceAddrs(v4Only bool) []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var v4, v6 []netip.Addr
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || slices.ContainsFunc(virtualInterfaces, func(p string) bool { return strings.HasPrefix(i.Name, p) }) {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			prefix, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			switch ip := prefix.Addr().Unmap(); {
			case !ip.IsGlobalUnicast():
			case ip.Is4():
				v4 = append(v4, ip)
			default:
				v6 = append(v6, ip)
			}
		}
	}
	if len(v4) > 0 || v4Only {
		return v4
	}
	return v6
}
