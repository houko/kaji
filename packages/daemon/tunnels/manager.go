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
	Args        func(localURL string, target protocol.TunnelExposureTarget) []string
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
			ID:          "tailscale",
			Label:       "Tailscale Funnel",
			Description: "Public HTTPS on this machine's tailnet name",
			DocsURL:     "https://tailscale.com/kb/1223/funnel",
			Binary:      "tailscale",
			Stability:   "stable",
			URLPattern:  httpsURLRe,
			Args: func(localURL string, _ protocol.TunnelExposureTarget) []string {
				return []string{"funnel", "--https=443", localURL}
			},
		},
	}
}

type exposure struct {
	snap   protocol.TunnelExposure
	cancel context.CancelFunc
	cmd    *exec.Cmd
}

type cachedBin struct {
	path      string
	ok        bool
	checkedAt time.Time
}

const binCacheTTL = 5 * time.Second

// Manager runs tunnel exposures keyed by exposure id, so several ports (daemon, workspace scripts, previews) can be public at once through any registered provider.
type Manager struct {
	mu              sync.RWMutex
	providers       map[string]Provider
	sortedProviders []Provider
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
		exposures:       make(map[string]*exposure),
		binPath:         make(map[string]string),
		binCache:        make(map[string]cachedBin),
	}
	for _, p := range builtins {
		m.providers[p.ID] = p
		m.sortedProviders = append(m.sortedProviders, p)
	}
	sort.Slice(m.sortedProviders, func(i, j int) bool { return m.sortedProviders[i].ID < m.sortedProviders[j].ID })
	return m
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
	return nil
}

// SetBinaryPath overrides the binary path for a tunnel provider (e.g. from cloudflared-tunnel plugin settings).
func (m *Manager) SetBinaryPath(provider, path string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(path) == "" {
		delete(m.binPath, provider)
	} else {
		m.binPath[provider] = strings.TrimSpace(path)
	}
	delete(m.binCache, provider)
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
	m.mu.RLock()
	if entry, ok := m.binCache[provider]; ok && now.Sub(entry.checkedAt) < binCacheTTL {
		if entry.ok || !forceMiss {
			m.mu.RUnlock()
			return entry.path, entry.ok
		}
	}
	override := m.binPath[provider]
	p, ok := m.providers[provider]
	m.mu.RUnlock()
	if !ok {
		return "", false
	}
	var resolved string
	var found bool
	if override != "" {
		if path, err := exec.LookPath(override); err == nil {
			resolved, found = path, true
		}
	}
	if !found {
		if path, err := exec.LookPath(p.Binary); err == nil {
			resolved, found = path, true
		}
	}
	m.mu.Lock()
	m.binCache[provider] = cachedBin{path: resolved, ok: found, checkedAt: now}
	m.mu.Unlock()
	return resolved, found
}

// Providers lists registered providers with their availability.
func (m *Manager) Providers() []protocol.TunnelProviderInfo {
	now := time.Now()
	m.mu.RLock()
	n := len(m.sortedProviders)
	out := make([]protocol.TunnelProviderInfo, n)
	var stale []int
	for i, p := range m.sortedProviders {
		info := protocol.TunnelProviderInfo{ID: p.ID, Label: p.Label, Description: p.Description, DocsURL: p.DocsURL}
		if entry, ok := m.binCache[p.ID]; ok && now.Sub(entry.checkedAt) < binCacheTTL {
			info.Available = entry.ok
			if !entry.ok {
				info.Reason = p.Binary + " not found on PATH"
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
	staleProvs := make([]Provider, len(stale))
	for j, idx := range stale {
		staleProvs[j] = m.sortedProviders[idx]
	}
	m.mu.RUnlock()
	for j, idx := range stale {
		p := staleProvs[j]
		_, ok := m.resolveBin(p.ID)
		out[idx].Available = ok
		if !ok {
			out[idx].Reason = p.Binary + " not found on PATH"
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
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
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

func isValidHostname(host string) bool {
	if host == "" {
		return false
	}
	if host[len(host)-1] == '.' {
		host = host[:len(host)-1]
		if host == "" {
			return false
		}
	}
	labelLen := 0
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c == '.' {
			if labelLen == 0 || host[i-1] == '-' {
				return false
			}
			labelLen = 0
			continue
		}
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlnum {
			if c != '-' || labelLen == 0 {
				return false
			}
		}
		labelLen++
		if labelLen > 63 {
			return false
		}
	}
	return labelLen > 0 && host[len(host)-1] != '-'
}

func validTargetHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for i := 0; i < len(host); i++ {
		switch host[i] {
		case ' ', '\t', '/', '\\', '?', '#', '@':
			return false
		}
	}
	if host[0] == '[' || host[len(host)-1] == ']' {
		a, err := netip.ParseAddr(strings.Trim(host, "[]"))
		return err == nil && a.Is6()
	}
	if strings.IndexByte(host, ':') >= 0 {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	if isValidHostname(host) {
		return true
	}
	_, err := netip.ParseAddr(host)
	return err == nil
}

// ExposureID is the default id of an exposure: provider, host and port.
func ExposureID(provider, host string, port int) string {
	return provider + ":" + net.JoinHostPort(host, strconv.Itoa(port))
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

	m.mu.Lock()
	if cur, ok := m.exposures[id]; ok {
		same := cur.snap.ProviderID == provider && cur.snap.Target.Host == host && cur.snap.Target.Port == req.Port
		live := cur.snap.State == protocol.TunnelStateReady || cur.snap.State == protocol.TunnelStateConnecting
		if same && live {
			snap := cur.snap
			m.mu.Unlock()
			return snap, nil
		}
	}
	m.mu.Unlock()
	m.Close(id)

	bin, ok := m.resolveBinFresh(provider, true)
	if !ok {
		return protocol.TunnelExposure{}, fmt.Errorf("%s CLI not found on PATH", p.Binary)
	}
	urlHost := host
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil && a.Is6() {
		urlHost = "[" + a.String() + "]"
	}
	localURL := "http://" + urlHost + ":" + strconv.Itoa(req.Port)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, p.Args(localURL, target)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return protocol.TunnelExposure{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return protocol.TunnelExposure{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return protocol.TunnelExposure{}, err
	}
	now := time.Now().UTC()
	e := &exposure{
		snap: protocol.TunnelExposure{
			ID:         id,
			ProviderID: provider,
			Target:     target,
			State:      protocol.TunnelStateConnecting,
			Stability:  p.Stability,
			CreatedAt:  now,
			UpdatedAt:  now,
		},
		cancel: cancel,
		cmd:    cmd,
	}
	m.mu.Lock()
	m.exposures[id] = e
	m.mu.Unlock()
	m.emit(e.snap)

	readyCh := make(chan struct{})
	var readyOnce sync.Once
	scan := func(s *bufio.Scanner) {
		for s.Scan() {
			found := p.URLPattern.FindString(s.Text())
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
			readyOnce.Do(func() { close(readyCh) })
		}
	}
	go scan(bufio.NewScanner(stdout))
	go scan(bufio.NewScanner(stderr))
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		owned := m.exposures[id] == e
		if owned {
			e.snap.State = protocol.TunnelStateClosed
			if err != nil && ctx.Err() == nil {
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

	timer := time.NewTimer(readyTimeout)
	defer timer.Stop()
	select {
	case <-readyCh:
	case <-timer.C:
	}
	m.mu.Lock()
	snap := e.snap
	m.mu.Unlock()
	return snap, nil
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
	now := time.Now()
	out := make([]protocol.TunnelStatus, 2)
	var stale [2]bool
	var anyStale bool
	m.mu.RLock()
	for i, bp := range builtinStatusProviders {
		st := protocol.TunnelStatus{Provider: bp.id}
		if entry, ok := m.binCache[bp.id]; ok && now.Sub(entry.checkedAt) < binCacheTTL {
			st.Installed = entry.ok
		} else {
			stale[i] = true
			anyStale = true
		}
		if e, ok := m.exposures[bp.exposureID]; ok {
			snap := e.snap
			st.Running = snap.State == protocol.TunnelStateReady || snap.State == protocol.TunnelStateConnecting
			st.PublicURL = snap.URL
			st.LocalAddr = "http://" + net.JoinHostPort(snap.Target.Host, strconv.Itoa(snap.Target.Port))
			st.Error = snap.Error
			created := snap.CreatedAt
			st.StartedAt = &created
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
	if ext := m.externalStatus(); len(ext) > 0 {
		return append(out, ext...)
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
