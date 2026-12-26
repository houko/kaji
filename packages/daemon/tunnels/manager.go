//go:build !js

package tunnels

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	cloudflareURLRe = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	httpsURLRe      = regexp.MustCompile(`https://[a-zA-Z0-9.-]+(?::\d+)?(?:/[^\s]*)?`)
	funnelURLRe     = regexp.MustCompile(`https://[a-zA-Z0-9.-]+\.ts\.net(?::\d+)?(?:/[^\s]*)?`)
	funnelSetupRe   = regexp.MustCompile(`https://login\.tailscale\.com/\S+`)
)

// readyTimeout bounds how long Expose waits for a provider to print its public URL before returning a connecting exposure.
var readyTimeout = 6 * time.Second

// Provider is a tunnel backend that exposes one local host:port as a public URL by running a CLI (Paseo RegisteredTunnelProvider).
type Provider struct {
	ID          string
	Label       string
	Description string
	DocsURL     string
	Binary      string // executable looked up on PATH unless overridden by SetBinaryPath
	Stability   string // "ephemeral" | "stable"
	URLPattern  *regexp.Regexp
	// SetupPattern, unless nil, finds the page on which the user has to allow the tunnel first, which the CLI then waits for.
	SetupPattern *regexp.Regexp
	Args         func(localURL string, target protocol.TunnelExposureTarget) []string
}

func builtinProviders() []Provider {
	return []Provider{
		{
			ID:          "cloudflared",
			Label:       "Cloudflare Tunnel",
			Description: "Quick tunnel on a random trycloudflare.com URL",
			DocsURL:     "https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/do-more-with-tunnels/trycloudflare/",
			Binary:      "cloudflared",
			Stability:   "ephemeral",
			URLPattern:  cloudflareURLRe,
			Args: func(localURL string, _ protocol.TunnelExposureTarget) []string {
				return []string{"tunnel", "--no-autoupdate", "--url", localURL}
			},
		},
		{
			ID:           "tailscale",
			Label:        "Tailscale Funnel",
			Description:  "Public HTTPS on this machine's tailnet name",
			DocsURL:      "https://tailscale.com/kb/1223/funnel",
			Binary:       "tailscale",
			Stability:    "stable",
			URLPattern:   funnelURLRe,
			SetupPattern: funnelSetupRe,
			Args: func(localURL string, _ protocol.TunnelExposureTarget) []string {
				return []string{"funnel", "--https=443", localURL}
			},
		},
	}
}

type exposure struct {
	snap      protocol.TunnelExposure
	localAddr string
	startedAt *time.Time
	cancel    context.CancelFunc
	cmd       *exec.Cmd
	// ready is closed once the URL is known, and ended once the CLI has exited.
	ready, ended chan struct{}
}

type cachedBin struct {
	path      string
	ok        bool
	checkedAt time.Time
}

const binCacheTTL = 5 * time.Second

type providerSlot struct {
	provider       Provider
	notFoundReason string
	binOverride    string
	binPath        string
	binOk          bool
	binCheckedAt   int64
}

// Manager runs tunnel exposures keyed by exposure id, so several ports (daemon, workspace scripts, previews) can be public at once through any registered provider.
type Manager struct {
	// startMu is held from the look for a running exposure until a new one is listed, so that two requests for one do not both start it. It is taken before mu.
	startMu         sync.Mutex
	mu              sync.RWMutex
	providers       map[string]Provider
	sortedProviders []Provider
	slots           []providerSlot
	slotIndex       map[string]int
	cloudflaredIdx  int
	tailscaleIdx    int
	exposures       map[string]*exposure
	binPath         map[string]string
	binCache        map[string]cachedBin
	onChange        func(protocol.TunnelExposure)

	external atomic.Pointer[externalState]
}

func NewManager() *Manager {
	builtins := builtinProviders()
	m := &Manager{
		providers:       make(map[string]Provider, len(builtins)),
		sortedProviders: make([]Provider, 0, len(builtins)),
		slotIndex:       make(map[string]int, len(builtins)),
		cloudflaredIdx:  -1,
		tailscaleIdx:    -1,
		exposures:       make(map[string]*exposure),
		binPath:         make(map[string]string),
		binCache:        make(map[string]cachedBin),
	}
	for _, p := range builtins {
		m.providers[p.ID] = p
		m.sortedProviders = append(m.sortedProviders, p)
	}
	sort.Slice(m.sortedProviders, func(i, j int) bool { return m.sortedProviders[i].ID < m.sortedProviders[j].ID })
	m.rebuildSlotsLocked()
	return m
}

func (m *Manager) rebuildSlotsLocked() {
	oldByID := make(map[string]providerSlot, len(m.slots))
	for _, sl := range m.slots {
		oldByID[sl.provider.ID] = sl
	}
	m.slots = make([]providerSlot, len(m.sortedProviders))
	clear(m.slotIndex)
	m.cloudflaredIdx = -1
	m.tailscaleIdx = -1
	for i, p := range m.sortedProviders {
		sl := providerSlot{
			provider:       p,
			notFoundReason: p.Binary + " not found on PATH",
			binOverride:    m.binPath[p.ID],
		}
		if prev, ok := oldByID[p.ID]; ok {
			sl.binPath = prev.binPath
			sl.binOk = prev.binOk
			sl.binCheckedAt = prev.binCheckedAt
		}
		m.slots[i] = sl
		m.slotIndex[p.ID] = i
		switch p.ID {
		case "cloudflared":
			m.cloudflaredIdx = i
		case "tailscale":
			m.tailscaleIdx = i
		}
	}
}

// OnChange registers a callback for every exposure state change.
func (m *Manager) OnChange(fn func(protocol.TunnelExposure)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

// RegisterProvider adds a provider; ids must be unique.
func (m *Manager) RegisterProvider(p Provider) error {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" || p.Binary == "" || p.Args == nil {
		return errors.New("tunnel provider needs an id, binary and args")
	}
	if p.URLPattern == nil {
		p.URLPattern = httpsURLRe
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.providers[p.ID]; dup {
		return fmt.Errorf("tunnel provider %q is already registered", p.ID)
	}
	m.providers[p.ID] = p
	m.sortedProviders = append(m.sortedProviders, p)
	sort.Slice(m.sortedProviders, func(i, j int) bool { return m.sortedProviders[i].ID < m.sortedProviders[j].ID })
	delete(m.binCache, p.ID)
	m.rebuildSlotsLocked()
	return nil
}

// SetBinaryPath overrides the binary path for a tunnel provider (e.g. from cloudflared-tunnel plugin settings).
func (m *Manager) SetBinaryPath(provider, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		delete(m.binPath, provider)
	} else {
		m.binPath[provider] = trimmed
	}
	delete(m.binCache, provider)
	if idx, ok := m.slotIndex[provider]; ok {
		m.slots[idx].binOverride = trimmed
		m.slots[idx].binCheckedAt = 0
	}
}

func normalizeProvider(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "tailscale-funnel" {
		return "tailscale"
	}
	return id
}

func (m *Manager) resolveBin(provider string) (string, bool) {
	return m.resolveBinFresh(provider, false)
}

func (m *Manager) resolveBinFresh(provider string, forceMiss bool) (string, bool) {
	now := time.Now()
	nowNano := now.UnixNano()
	m.mu.RLock()
	if idx, ok := m.slotIndex[provider]; ok {
		sl := &m.slots[idx]
		if sl.binCheckedAt != 0 && nowNano-sl.binCheckedAt < int64(binCacheTTL) {
			if sl.binOk || !forceMiss {
				path, ok := sl.binPath, sl.binOk
				m.mu.RUnlock()
				return path, ok
			}
		}
		override := sl.binOverride
		binary := sl.provider.Binary
		m.mu.RUnlock()
		var resolved string
		var found bool
		if override != "" {
			if path, err := exec.LookPath(override); err == nil {
				resolved, found = path, true
			}
		}
		if !found {
			if path, err := exec.LookPath(binary); err == nil {
				resolved, found = path, true
			}
		}
		m.mu.Lock()
		m.binCache[provider] = cachedBin{path: resolved, ok: found, checkedAt: now}
		if curIdx, ok := m.slotIndex[provider]; ok {
			m.slots[curIdx].binPath = resolved
			m.slots[curIdx].binOk = found
			m.slots[curIdx].binCheckedAt = nowNano
		}
		m.mu.Unlock()
		return resolved, found
	}
	m.mu.RUnlock()
	return "", false
}

// Providers lists registered providers with their availability.
func (m *Manager) Providers() []protocol.TunnelProviderInfo {
	nowNano := time.Now().UnixNano()
	m.mu.RLock()
	n := len(m.slots)
	out := make([]protocol.TunnelProviderInfo, n)
	var staleBuf [4]int
	stale := staleBuf[:0]
	for i := range m.slots {
		sl := &m.slots[i]
		p := sl.provider
		info := protocol.TunnelProviderInfo{ID: p.ID, Label: p.Label, Description: p.Description, DocsURL: p.DocsURL}
		if sl.binCheckedAt != 0 && nowNano-sl.binCheckedAt < int64(binCacheTTL) {
			info.Available = sl.binOk
			if !sl.binOk {
				info.Reason = sl.notFoundReason
			}
		} else {
			stale = append(stale, i)
		}
		out[i] = info
	}
	if len(stale) == 0 {
		m.mu.RUnlock()
		return out
	}
	// Resolve only stale entries outside the lock.
	staleProvs := make([]providerSlot, len(stale))
	for j, idx := range stale {
		staleProvs[j] = m.slots[idx]
	}
	m.mu.RUnlock()
	for j, idx := range stale {
		sl := staleProvs[j]
		_, ok := m.resolveBin(sl.provider.ID)
		out[idx].Available = ok
		if !ok {
			out[idx].Reason = sl.notFoundReason
		}
	}
	return out
}

// List returns every exposure, oldest first.
func (m *Manager) List() []protocol.TunnelExposure {
	m.mu.RLock()
	out := make([]protocol.TunnelExposure, 0, len(m.exposures))
	for _, e := range m.exposures {
		out = append(out, e.snap)
	}
	m.mu.RUnlock()
	slices.SortFunc(out, func(a, b protocol.TunnelExposure) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// Get returns one exposure.
func (m *Manager) Get(id string) (protocol.TunnelExposure, bool) {
	m.mu.RLock()
	e, ok := m.exposures[id]
	if !ok {
		m.mu.RUnlock()
		return protocol.TunnelExposure{}, false
	}
	snap := e.snap
	m.mu.RUnlock()
	return snap, true
}

func validTargetHost(host string) bool {
	n := len(host)
	if n == 0 || n > 253 {
		return false
	}
	if host[0] == '[' || host[n-1] == ']' {
		for i := 0; i < n; i++ {
			switch host[i] {
			case ' ', '\t', '/', '\\', '?', '#', '@':
				return false
			}
		}
		a, err := netip.ParseAddr(strings.Trim(host, "[]"))
		return err == nil && a.Is6()
	}
	// Single-pass scan validating disallowed chars, colon presence, and RFC hostname rules together.
	end := n
	if host[end-1] == '.' {
		end--
	}
	validHost := end > 0
	labelLen := 0
	hasColon := false
	for i := 0; i < n; i++ {
		c := host[i]
		switch c {
		case ' ', '\t', '/', '\\', '?', '#', '@':
			return false
		case ':':
			hasColon = true
			validHost = false
			continue
		}
		if !validHost || i >= end {
			continue
		}
		if c == '.' {
			if labelLen == 0 || host[i-1] == '-' {
				validHost = false
			}
			labelLen = 0
			continue
		}
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum {
			if c != '-' || labelLen == 0 {
				validHost = false
				continue
			}
		}
		labelLen++
		if labelLen > 63 {
			validHost = false
		}
	}
	if hasColon {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	if validHost && labelLen > 0 && host[end-1] != '-' {
		return true
	}
	_, err := netip.ParseAddr(host)
	return err == nil
}

// ExposureID is the default id of an exposure: provider, host and port.
func ExposureID(provider, host string, port int) string {
	var buf [128]byte
	b := buf[:0]
	b = append(b, provider...)
	b = append(b, ':')
	if strings.IndexByte(host, ':') >= 0 {
		b = append(b, '[')
		b = append(b, host...)
		b = append(b, ']')
	} else {
		b = append(b, host...)
	}
	b = append(b, ':')
	b = strconv.AppendInt(b, int64(port), 10)
	return string(b)
}

func (m *Manager) emit(snap protocol.TunnelExposure) {
	m.mu.Lock()
	fn := m.onChange
	m.mu.Unlock()
	if fn != nil {
		fn(snap)
	}
}

// Expose starts (or returns the running) exposure of req.Host:req.Port through req.ProviderID. It waits briefly for the public URL; a slower provider keeps reporting through OnChange.
func (m *Manager) Expose(req protocol.TunnelExposureOpenRequest) (protocol.TunnelExposure, error) {
	provider := normalizeProvider(req.ProviderID)
	host := strings.TrimSpace(req.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	if !validTargetHost(host) {
		return protocol.TunnelExposure{}, fmt.Errorf("invalid tunnel target host %q", host)
	}
	if req.Port < 1 || req.Port > 65535 {
		return protocol.TunnelExposure{}, fmt.Errorf("invalid tunnel target port %d", req.Port)
	}
	m.mu.Lock()
	p, ok := m.providers[provider]
	m.mu.Unlock()
	if !ok {
		return protocol.TunnelExposure{}, fmt.Errorf("unsupported tunnel provider %q", req.ProviderID)
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = ExposureID(provider, host, req.Port)
	}
	target := protocol.TunnelExposureTarget{Host: host, Port: req.Port, Label: req.Label, Slug: req.Slug}

	m.startMu.Lock()
	if cur, ok := m.Get(id); ok && cur.ProviderID == provider && cur.Target.Host == host && cur.Target.Port == req.Port &&
		(cur.State == protocol.TunnelStateReady || cur.State == protocol.TunnelStateConnecting) {
		m.startMu.Unlock()
		return cur, nil
	}
	m.Close(id)
	e, err := m.start(id, p, target)
	m.startMu.Unlock()
	if err != nil {
		return protocol.TunnelExposure{}, err
	}

	timer := time.NewTimer(readyTimeout)
	defer timer.Stop()
	select {
	case <-e.ready:
	case <-e.ended:
	case <-timer.C:
	}
	m.mu.Lock()
	snap := e.snap
	m.mu.Unlock()
	switch snap.State {
	case protocol.TunnelStateError:
		return protocol.TunnelExposure{}, fmt.Errorf("%s: %s", p.Label, snap.Error)
	case protocol.TunnelStateClosed:
		return protocol.TunnelExposure{}, fmt.Errorf("%s: its command ended without an address", p.Label)
	}
	return snap, nil
}

// start runs p's CLI for target and lists it as the exposure id. The caller holds startMu.
func (m *Manager) start(id string, p Provider, target protocol.TunnelExposureTarget) (*exposure, error) {
	bin, ok := m.resolveBinFresh(p.ID, true)
	if !ok {
		return nil, fmt.Errorf("%s CLI not found on PATH", p.Binary)
	}
	urlHost := target.Host
	if a, err := netip.ParseAddr(strings.Trim(target.Host, "[]")); err == nil && a.Is6() {
		urlHost = "[" + a.String() + "]"
	}
	localURL := "http://" + urlHost + ":" + strconv.Itoa(target.Port)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, p.Args(localURL, target)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	now := time.Now().UTC()
	startedAt := now
	e := &exposure{
		snap: protocol.TunnelExposure{
			ID:         id,
			ProviderID: p.ID,
			Target:     target,
			State:      protocol.TunnelStateConnecting,
			Stability:  p.Stability,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
		localAddr: "http://" + net.JoinHostPort(target.Host, strconv.Itoa(target.Port)),
		startedAt: &startedAt,
		cancel:    cancel,
		cmd:       cmd,
		ready:     make(chan struct{}),
		ended:     make(chan struct{}),
	}
	m.mu.Lock()
	m.exposures[id] = e
	m.mu.Unlock()
	m.emit(e.snap)

	var readyOnce sync.Once
	requireHTTPS := p.URLPattern == cloudflareURLRe || p.URLPattern == httpsURLRe || p.URLPattern == funnelURLRe
	requireTailscaleSetup := p.SetupPattern == funnelSetupRe
	scan := func(s *bufio.Scanner) {
		for s.Scan() {
			line := s.Text()
			if p.SetupPattern != nil && (!requireTailscaleSetup || strings.Contains(line, "https://login.tailscale.com/")) {
				if page := p.SetupPattern.FindString(line); page != "" {
					m.mu.Lock()
					e.snap.Error = "it has to be allowed first; open " + page + " and start the tunnel again"
					m.mu.Unlock()
					cancel()
					continue
				}
			}
			if requireHTTPS && !strings.Contains(line, "https://") {
				continue
			}
			found := p.URLPattern.FindString(line)
			if found == "" {
				continue
			}
			m.mu.Lock()
			changed := m.exposures[id] == e && e.snap.URL == ""
			if changed {
				e.snap.URL = found
				e.snap.State = protocol.TunnelStateReady
				e.snap.UpdatedAt = time.Now().UTC()
			}
			snap := e.snap
			m.mu.Unlock()
			if changed {
				m.emit(snap)
			}
			readyOnce.Do(func() { close(e.ready) })
		}
	}
	go scan(bufio.NewScanner(stdout))
	go scan(bufio.NewScanner(stderr))
	go func() {
		err := cmd.Wait()
		defer close(e.ended)
		m.mu.Lock()
		owned := m.exposures[id] == e
		if owned {
			e.snap.State = protocol.TunnelStateClosed
			if e.snap.Error != "" {
				e.snap.State = protocol.TunnelStateError
			} else if err != nil && ctx.Err() == nil {
				e.snap.State = protocol.TunnelStateError
				e.snap.Error = err.Error()
			}
			e.snap.UpdatedAt = time.Now().UTC()
		}
		snap := e.snap
		m.mu.Unlock()
		if owned {
			m.emit(snap)
		}
	}()
	return e, nil
}

// Close stops an exposure and reports whether one existed.
func (m *Manager) Close(id string) bool {
	m.mu.Lock()
	e, ok := m.exposures[id]
	delete(m.exposures, id)
	m.mu.Unlock()
	if !ok {
		return false
	}
	e.cancel()
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
	}
	snap := e.snap
	snap.State = protocol.TunnelStateClosed
	snap.UpdatedAt = time.Now().UTC()
	m.emit(snap)
	return true
}

// CloseMatching closes every exposure whose id has prefix.
func (m *Manager) CloseMatching(prefix string) {
	m.mu.Lock()
	var ids []string
	for id := range m.exposures {
		if strings.HasPrefix(id, prefix) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Close(id)
	}
}

func (m *Manager) CloseAll() {
	m.CloseMatching("")
	m.closeExternals()
}

// --- Daemon tunnel API (one exposure of the daemon itself per provider) ---

const (
	daemonCloudflaredID = "daemon:cloudflared"
	daemonTailscaleID   = "daemon:tailscale"
)

func daemonExposureID(provider string) string {
	switch provider {
	case "cloudflared":
		return daemonCloudflaredID
	case "tailscale":
		return daemonTailscaleID
	}
	return "daemon:" + provider
}

var builtinStatusProviders = [2]struct {
	id         string
	exposureID string
}{
	{"cloudflared", daemonCloudflaredID},
	{"tailscale", daemonTailscaleID},
}

// Status returns the daemon exposure status for both built-in providers.
func (m *Manager) Status() []protocol.TunnelStatus {
	nowNano := time.Now().UnixNano()
	extProvs := m.externalProviders()
	out := make([]protocol.TunnelStatus, 2, 2+len(extProvs))
	var stale [2]bool
	var anyStale bool
	m.mu.RLock()
	slotIndices := [2]int{m.cloudflaredIdx, m.tailscaleIdx}
	hasExposures := len(m.exposures) > 0
	for i, bp := range builtinStatusProviders {
		st := protocol.TunnelStatus{Provider: bp.id}
		if idx := slotIndices[i]; idx >= 0 {
			sl := &m.slots[idx]
			if sl.binCheckedAt != 0 && nowNano-sl.binCheckedAt < int64(binCacheTTL) {
				st.Installed = sl.binOk
			} else {
				stale[i] = true
				anyStale = true
			}
		} else {
			stale[i] = true
			anyStale = true
		}
		if hasExposures {
			if e, ok := m.exposures[bp.exposureID]; ok {
				snap := e.snap
				st.Running = snap.State == protocol.TunnelStateReady || snap.State == protocol.TunnelStateConnecting
				st.PublicURL = snap.URL
				if e.localAddr != "" {
					st.LocalAddr = e.localAddr
				} else {
					st.LocalAddr = "http://" + net.JoinHostPort(snap.Target.Host, strconv.Itoa(snap.Target.Port))
				}
				st.Error = snap.Error
				if e.startedAt != nil {
					st.StartedAt = e.startedAt
				} else {
					created := snap.CreatedAt
					st.StartedAt = &created
				}
			}
		}
		out[i] = st
	}
	m.mu.RUnlock()
	if anyStale {
		for i, bp := range builtinStatusProviders {
			if stale[i] {
				_, installed := m.resolveBin(bp.id)
				out[i].Installed = installed
			}
		}
	}
	if len(extProvs) > 0 {
		out = m.appendExternalStatus(out, extProvs)
	}
	return out
}

// Start exposes the daemon (localAddr such as "http://127.0.0.1:6767") through provider.
func (m *Manager) Start(provider, localAddr string) (protocol.TunnelStatus, error) {
	provider = normalizeProvider(provider)
	if p := m.findExternal(provider); p != nil && provider != "cloudflared" && provider != "tailscale" {
		if !strings.HasPrefix(localAddr, "http://") && !strings.HasPrefix(localAddr, "https://") {
			localAddr = "http://" + localAddr
		}
		return m.startExternal(p, localAddr)
	}
	if provider != "cloudflared" && provider != "tailscale" {
		return protocol.TunnelStatus{}, fmt.Errorf("unsupported tunnel provider %q (use cloudflared or tailscale)", provider)
	}
	addr := strings.TrimPrefix(strings.TrimPrefix(localAddr, "http://"), "https://")
	host, portStr, err := net.SplitHostPort(strings.TrimRight(addr, "/"))
	if err != nil {
		return protocol.TunnelStatus{}, fmt.Errorf("invalid local address %q: %w", localAddr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return protocol.TunnelStatus{}, fmt.Errorf("invalid local port %q", portStr)
	}
	if _, installed := m.resolveBinFresh(provider, true); !installed {
		return protocol.TunnelStatus{Provider: provider, Installed: false, Error: provider + " binary not found on PATH"}, fmt.Errorf("%s CLI not found on PATH", provider)
	}
	e, err := m.Expose(protocol.TunnelExposureOpenRequest{ID: daemonExposureID(provider), ProviderID: provider, Host: host, Port: port, Label: "Kaji daemon"})
	if err != nil {
		return protocol.TunnelStatus{}, err
	}
	created := e.CreatedAt
	return protocol.TunnelStatus{
		Provider:  provider,
		Installed: true,
		Running:   e.State == protocol.TunnelStateReady || e.State == protocol.TunnelStateConnecting,
		PublicURL: e.URL,
		LocalAddr: localAddr,
		Error:     e.Error,
		StartedAt: &created,
	}, nil
}

// Stop terminates the daemon exposure of provider.
func (m *Manager) Stop(provider string) error {
	if m.stopExternal(normalizeProvider(provider)) {
		return nil
	}
	if !m.Close(daemonExposureID(normalizeProvider(provider))) {
		return errors.New("tunnel not running")
	}
	return nil
}
