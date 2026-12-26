//go:build !js

package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Link states reported in ConnectedHost.Status.
const (
	LinkConnecting = "connecting"
	LinkOnline     = "online"
	LinkOffline    = "offline"
	LinkError      = "error"
	LinkDisabled   = "disabled"
)

const (
	linkConnectTimeout = 10 * time.Second
	linkMaxBackoff     = 30 * time.Second
)

// ErrHostNotConnected is returned when a call targets a host whose link is not online.
var ErrHostNotConnected = errors.New("connected host is not online")

// hostIndex holds immutable O(1) lookup maps for saved connected hosts.
// byExact combines ID, ServerID, and exact-case Name in precedence order (ID > ServerID > Name)
// so common lookups finish in a single map probe; byName handles case-insensitive name fallback.
type hostIndex struct {
	byExact map[string]protocol.ConnectedHost
	byName  map[string]protocol.ConnectedHost // lowercased host name
}

func buildHostIndex(hosts []protocol.ConnectedHost) *hostIndex {
	idx := &hostIndex{
		byExact: make(map[string]protocol.ConnectedHost, len(hosts)*3),
		byName:  make(map[string]protocol.ConnectedHost, len(hosts)),
	}
	// Populate in reverse precedence order so higher-priority keys overwrite lower-priority ones,
	// while preserving first-host-wins within each tier.
	for _, h := range hosts {
		if h.Name != "" {
			lower := strings.ToLower(h.Name)
			if _, exists := idx.byName[lower]; !exists {
				idx.byName[lower] = h
				idx.byExact[h.Name] = h
			}
		}
	}
	seenServer := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" {
			if _, exists := seenServer[h.ServerID]; !exists {
				seenServer[h.ServerID] = struct{}{}
				idx.byExact[h.ServerID] = h
			}
		}
	}
	for _, h := range hosts {
		idx.byExact[h.ID] = h
	}
	return idx
}

// LinkManager keeps one persistent daemon link per enabled connected host (Paseo server/connected-hosts): it reconnects with capped backoff, pins the destination serverId on first contact, refuses self, duplicate and changed identities until the host is updated, and forwards calls for routed APIs and session delegation.
type LinkManager struct {
	store         *store.Store
	localServerID string
	onChange      func()

	mu     sync.Mutex
	links  map[string]*hostLink
	closed bool
	// onEvent receives the push events a linked host sends this daemon, with the saved host's ID.
	onEvent atomic.Pointer[func(hostID string, sm protocol.SessionMessage)]
	index   atomic.Pointer[hostIndex]
}

type hostLink struct {
	cancel context.CancelFunc

	mu       sync.Mutex
	cfg      protocol.ConnectedHost
	cli      *client.Client
	status   string
	err      string
	serverID string
	version  string
	lastSeen *time.Time
	latency  int64
	// duplicateOf is the ID of the host this one was refused as a duplicate of.
	duplicateOf string
}

// NewLinkManager creates a link manager; onChange is called (from any goroutine) whenever a host's live status changes.
func NewLinkManager(st *store.Store, localServerID string, onChange func()) *LinkManager {
	m := &LinkManager{
		store:         st,
		localServerID: localServerID,
		onChange:      onChange,
		links:         make(map[string]*hostLink),
	}
	return m
}

// SetEventHandler registers fn to receive the push events linked hosts send this daemon (from the links' read goroutines), such as workspace.mirror.changed for the mirrors it subscribed to.
func (m *LinkManager) SetEventHandler(fn func(hostID string, sm protocol.SessionMessage)) {
	if fn == nil {
		m.onEvent.Store(nil)
		return
	}
	m.onEvent.Store(&fn)
}

func (m *LinkManager) dispatchEvent(hostID string, sm protocol.SessionMessage) {
	if p := m.onEvent.Load(); p != nil && *p != nil {
		(*p)(hostID, sm)
	}
}

// DialHostTransport opens a fresh physical session to a host; routed sessions use one each so every route stays isolated on the destination.
func DialHostTransport(ctx context.Context, h protocol.ConnectedHost) (relay.Transport, error) {
	url := strings.TrimSpace(h.URL)
	if url == "" {
		return nil, fmt.Errorf("host %q has no url", h.Name)
	}
	return client.DialTransport(ctx, url)
}

func (m *LinkManager) notify() {
	if m.onChange != nil {
		m.onChange()
	}
}

// Sync reconciles running links with the saved hosts: it starts links for new or changed enabled hosts and stops links for removed or disabled ones.
func (m *LinkManager) Sync() {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return
	}
	m.index.Store(buildHostIndex(hosts))
	want := make(map[string]protocol.ConnectedHost, len(hosts))
	for _, h := range hosts {
		if !h.Disabled {
			want[h.ID] = h
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	var stop []*hostLink
	for id, l := range m.links {
		h, ok := want[id]
		if !ok || linkConfigChanged(l.config(), h) {
			stop = append(stop, l)
			delete(m.links, id)
		}
	}
	// A refused duplicate gets another try once the host it duplicates is gone, disabled or connects elsewhere.
	for id, l := range m.links {
		l.mu.Lock()
		other := l.duplicateOf
		l.mu.Unlock()
		if other != "" && m.links[other] == nil {
			stop = append(stop, l)
			delete(m.links, id)
		}
	}
	var start []*hostLink
	for id, h := range want {
		if _, ok := m.links[id]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		l := &hostLink{cfg: h, cancel: cancel, status: LinkConnecting, serverID: h.ServerID}
		m.links[id] = l
		start = append(start, l)
		go m.run(ctx, l)
	}
	m.mu.Unlock()
	for _, l := range stop {
		l.stop()
	}
	if len(stop) > 0 || len(start) > 0 {
		m.notify()
	}
}

func linkConfigChanged(a, b protocol.ConnectedHost) bool {
	return a.URL != b.URL || a.AuthToken != b.AuthToken || a.ServerID != b.ServerID
}

func (l *hostLink) config() protocol.ConnectedHost {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func (l *hostLink) stop() {
	l.cancel()
	l.mu.Lock()
	cli := l.cli
	l.cli = nil
	l.mu.Unlock()
	if cli != nil {
		_ = cli.Close()
	}
}

// Close stops every link.
func (m *LinkManager) Close() {
	m.mu.Lock()
	m.closed = true
	links := make([]*hostLink, 0, len(m.links))
	for _, l := range m.links {
		links = append(links, l)
	}
	m.links = make(map[string]*hostLink)
	m.mu.Unlock()
	for _, l := range links {
		l.stop()
	}
}

func (l *hostLink) set(status, errMsg string) {
	l.mu.Lock()
	l.status = status
	l.err = errMsg
	l.mu.Unlock()
}

func (m *LinkManager) run(ctx context.Context, l *hostLink) {
	attempt := 0
	for ctx.Err() == nil {
		l.set(LinkConnecting, "")
		m.notify()
		disconnected := make(chan struct{})
		var once sync.Once
		start := time.Now()
		cctx, cancel := context.WithTimeout(ctx, linkConnectTimeout)
		cli, err := m.connect(cctx, l.config(), func() { once.Do(func() { close(disconnected) }) })
		cancel()
		if err != nil {
			attempt++
			l.set(LinkOffline, err.Error())
			m.notify()
			if !l.waitBackoff(ctx, attempt) {
				return
			}
			continue
		}
		if credential := cli.ServerInfo().IssuedCredential; credential != "" {
			m.keepCredential(l, credential)
		}
		if fatal := m.checkIdentity(l, cli.ServerInfo()); fatal != "" {
			_ = cli.Close()
			l.set(LinkError, fatal)
			m.notify()
			// Identity problems need a change of the saved hosts, after which Sync restarts the link; do not spend retries on them.
			<-ctx.Done()
			return
		}
		attempt = 0
		now := time.Now().UTC()
		info := cli.ServerInfo()
		l.mu.Lock()
		l.cli = cli
		l.status = LinkOnline
		l.err = ""
		l.version = info.Version
		l.lastSeen = &now
		l.latency = time.Since(start).Milliseconds()
		l.mu.Unlock()
		m.notify()
		select {
		case <-ctx.Done():
			_ = cli.Close()
			return
		case <-disconnected:
		}
		l.mu.Lock()
		if l.cli == cli {
			l.cli = nil
		}
		l.mu.Unlock()
		_ = cli.Close()
		attempt++
		l.set(LinkOffline, "connection lost")
		m.notify()
		if !l.waitBackoff(ctx, attempt) {
			return
		}
	}
}

func (l *hostLink) waitBackoff(ctx context.Context, attempt int) bool {
	delay := time.Duration(attempt) * time.Second
	if delay > linkMaxBackoff {
		delay = linkMaxBackoff
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (m *LinkManager) connect(ctx context.Context, h protocol.ConnectedHost, onDisconnect func()) (*client.Client, error) {
	url := strings.TrimSpace(h.URL)
	if url == "" {
		return nil, fmt.Errorf("host %q has no url", h.Name)
	}
	cli := client.New(client.Options{
		URL:        url,
		ClientType: protocol.ClientCLI,
		ClientName: "Kaji host link",
		AuthToken:  h.AuthToken,
	}, client.EventHandlers{
		OnDisconnect: func(error) { onDisconnect() },
		OnEvent:      func(sm protocol.SessionMessage) { m.dispatchEvent(h.ID, sm) },
	})
	if err := cli.Connect(ctx); err != nil {
		return nil, err
	}
	return cli, nil
}

// keepCredential replaces the pairing invitation a host was added with by the credential the host issued for it, because an invitation works once and the link has to come back.
func (m *LinkManager) keepCredential(l *hostLink, credential string) {
	cfg := l.config()
	h, ok := m.storedHost(cfg.ID)
	if !ok || h.AuthToken != cfg.AuthToken {
		// The host was removed or got another credential while the link dialed.
		return
	}
	h.AuthToken = credential
	// Saved first: should Sync run in between, it starts the link again with the credential and not with the used invitation.
	_, err := m.store.SaveConnectedHost(h)
	l.mu.Lock()
	l.cfg.AuthToken = credential
	l.mu.Unlock()
	if err != nil {
		return
	}
	if hosts, err := m.store.ListConnectedHosts(); err == nil {
		m.index.Store(buildHostIndex(hosts))
	}
}

// checkIdentity pins the destination serverId on first contact and returns a non-empty error for self, duplicate or changed identities.
func (m *LinkManager) checkIdentity(l *hostLink, info protocol.ServerInfoPayload) string {
	if info.ServerID == "" {
		return "destination did not report a serverId"
	}
	if info.ServerID == m.localServerID {
		return "this host is the local daemon"
	}
	cfg := l.config()
	m.mu.Lock()
	for id, other := range m.links {
		if other == l || id == cfg.ID {
			continue
		}
		other.mu.Lock()
		dup := other.status == LinkOnline && other.serverID == info.ServerID
		other.mu.Unlock()
		if dup {
			// Set before Sync can take the other link away, so it does not miss this one.
			l.mu.Lock()
			l.duplicateOf = id
			l.mu.Unlock()
			m.mu.Unlock()
			if learned, ok := m.storedHost(id); ok && learned.FromFleet && !cfg.FromFleet {
				// The user's own record wins over the learned one. Once that is gone, Sync tries this link again.
				if err := m.store.DeleteConnectedHost(id); err == nil {
					go m.Sync()
				}
			}
			return fmt.Sprintf("duplicate of connected host %q", other.config().Name)
		}
	}
	m.mu.Unlock()

	l.mu.Lock()
	pinned := l.serverID
	l.mu.Unlock()
	if pinned != "" && pinned != info.ServerID {
		return fmt.Sprintf("destination identity changed (pinned %s, got %s); update the host with replaceIdentity to accept it", pinned, info.ServerID)
	}
	if pinned == "" {
		// Pin onto the stored record, not the copy the link started with, so name edits made while dialing survive and a host removed meanwhile is not saved back.
		if h, ok := m.storedHost(cfg.ID); ok {
			h.ServerID = info.ServerID
			h.Version = info.Version
			h.Error = ""
			if !h.FromFleet && !ownedByOneDaemon(h) {
				// A user added this host just now, which also makes this daemon a member again if it was removed before.
				_ = m.store.JoinFleet(info.ServerID)
				_ = m.store.JoinFleet(m.localServerID)
			}
			if saved, err := m.store.SaveConnectedHost(h); err == nil {
				cfg = saved
				if hosts, err := m.store.ListConnectedHosts(); err == nil {
					m.index.Store(buildHostIndex(hosts))
				}
			}
		} else {
			cfg.ServerID = info.ServerID
		}
	}
	l.mu.Lock()
	l.cfg = cfg
	l.serverID = info.ServerID
	l.mu.Unlock()
	return ""
}

func (m *LinkManager) storedHost(id string) (protocol.ConnectedHost, bool) {
	hosts, err := m.store.ListConnectedHosts()
	if err != nil {
		return protocol.ConnectedHost{}, false
	}
	for _, h := range hosts {
		if h.ID == id {
			return h, true
		}
	}
	return protocol.ConnectedHost{}, false
}

// Overlay merges live link status into saved host records.
func (m *LinkManager) Overlay(hosts []protocol.ConnectedHost) []protocol.ConnectedHost {
	out := make([]protocol.ConnectedHost, len(hosts))
	copy(out, hosts)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range out {
		if out[i].Disabled {
			out[i].Status = LinkDisabled
			continue
		}
		l := m.links[out[i].ID]
		if l == nil {
			continue
		}
		l.mu.Lock()
		out[i].Status = l.status
		out[i].Error = l.err
		if l.serverID != "" {
			out[i].ServerID = l.serverID
		}
		if l.version != "" {
			out[i].Version = l.version
		}
		if l.lastSeen != nil {
			out[i].LastSeenAt = l.lastSeen
		}
		if l.latency > 0 {
			out[i].LatencyMs = l.latency
		}
		l.mu.Unlock()
	}
	return out
}

// Resolve finds a saved host by id, pinned serverId, or name.
func (m *LinkManager) Resolve(ref string) (protocol.ConnectedHost, bool) {
	if len(ref) > 0 && (ref[0] <= ' ' || ref[len(ref)-1] <= ' ') {
		ref = strings.TrimSpace(ref)
	}
	if ref == "" {
		return protocol.ConnectedHost{}, false
	}
	idx := m.index.Load()
	if idx == nil {
		hosts, err := m.store.ListConnectedHosts()
		if err != nil {
			return protocol.ConnectedHost{}, false
		}
		idx = buildHostIndex(hosts)
		m.index.Store(idx)
	}
	if h, ok := idx.byExact[ref]; ok {
		return h, true
	}
	nameKey := ref
	for i := 0; i < len(ref); i++ {
		if (ref[i] >= 'A' && ref[i] <= 'Z') || ref[i] >= 0x80 {
			nameKey = strings.ToLower(ref)
			break
		}
	}
	if h, ok := idx.byName[nameKey]; ok {
		return h, true
	}
	return protocol.ConnectedHost{}, false
}

// onlineHost is a host whose link is up.
type onlineHost struct {
	host protocol.ConnectedHost
	cli  *client.Client
}

func (m *LinkManager) online() []onlineHost {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []onlineHost
	for _, l := range m.links {
		l.mu.Lock()
		if l.status == LinkOnline && l.cli != nil {
			out = append(out, onlineHost{host: l.cfg, cli: l.cli})
		}
		l.mu.Unlock()
	}
	return out
}

// answers reports whether the daemon with this serverId is at url and lets this one in without a credential.
func (m *LinkManager) answers(ctx context.Context, url, serverID string) bool {
	ctx, cancel := context.WithTimeout(ctx, linkConnectTimeout)
	defer cancel()
	cli := client.New(client.Options{URL: url, ClientType: protocol.ClientCLI, ClientName: "Kaji host link"}, client.EventHandlers{})
	if err := cli.Connect(ctx); err != nil {
		return false
	}
	defer cli.Close()
	return cli.ServerInfo().ServerID == serverID
}

// IsLocal reports whether ref names the local daemon (empty, its serverId, or "local").
func (m *LinkManager) IsLocal(ref string) bool {
	ref = strings.TrimSpace(ref)
	return ref == "" || ref == m.localServerID || strings.EqualFold(ref, "local")
}

// Client returns the live link client for a host reference.
func (m *LinkManager) Client(ref string) (*client.Client, protocol.ConnectedHost, error) {
	h, ok := m.Resolve(ref)
	if !ok {
		return nil, protocol.ConnectedHost{}, fmt.Errorf("connected host %q not found", ref)
	}
	m.mu.Lock()
	l := m.links[h.ID]
	m.mu.Unlock()
	if l == nil {
		return nil, h, fmt.Errorf("%w: %s is disabled", ErrHostNotConnected, h.Name)
	}
	l.mu.Lock()
	cli, reason := l.cli, l.err
	l.mu.Unlock()
	if cli == nil || !cli.Connected() {
		if reason != "" {
			return nil, h, fmt.Errorf("%w: %s: %s", ErrHostNotConnected, h.Name, reason)
		}
		return nil, h, fmt.Errorf("%w: %s", ErrHostNotConnected, h.Name)
	}
	return cli, h, nil
}

// Call forwards one session RPC to a connected host over its persistent link.
func (m *LinkManager) Call(ctx context.Context, ref, msgType string, req, out any) error {
	cli, _, err := m.Client(ref)
	if err != nil {
		return err
	}
	return cli.Call(ctx, msgType, req, out)
}
