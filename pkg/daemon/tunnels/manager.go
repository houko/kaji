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
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

var (
	cloudflareURLRe = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	httpsURLRe      = regexp.MustCompile(`https://[a-zA-Z0-9.-]+(?::\d+)?(?:/[^\s]*)?`)
	hostnameRe      = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*\.?$`)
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

// Manager runs tunnel exposures keyed by exposure id, so several ports (daemon, workspace scripts, previews) can be public at once through any registered provider.
type Manager struct {
	mu        sync.Mutex
	providers map[string]Provider
	exposures map[string]*exposure
	binPath   map[string]string
	onChange  func(protocol.TunnelExposure)
	extOnce   sync.Once
	external  *externalState
}

func NewManager() *Manager {
	m := &Manager{
		providers: make(map[string]Provider),
		exposures: make(map[string]*exposure),
		binPath:   make(map[string]string),
	}
	for _, p := range builtinProviders() {
		m.providers[p.ID] = p
	}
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
}

func normalizeProvider(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "tailscale-funnel" {
		return "tailscale"
	}
	return id
}

func (m *Manager) resolveBin(provider string) (string, bool) {
	m.mu.Lock()
	override := m.binPath[provider]
	p, ok := m.providers[provider]
	m.mu.Unlock()
	if !ok {
		return "", false
	}
	if override != "" {
		if path, err := exec.LookPath(override); err == nil {
			return path, true
		}
	}
	path, err := exec.LookPath(p.Binary)
	return path, err == nil
}

// Providers lists registered providers with their availability.
func (m *Manager) Providers() []protocol.TunnelProviderInfo {
	m.mu.Lock()
	list := make([]Provider, 0, len(m.providers))
	for _, p := range m.providers {
		list = append(list, p)
	}
	m.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	out := make([]protocol.TunnelProviderInfo, 0, len(list))
	for _, p := range list {
		_, ok := m.resolveBin(p.ID)
		info := protocol.TunnelProviderInfo{ID: p.ID, Label: p.Label, Description: p.Description, DocsURL: p.DocsURL, Available: ok}
		if !ok {
			info.Reason = p.Binary + " not found on PATH"
		}
		out = append(out, info)
	}
	return out
}

// List returns every exposure, oldest first.
func (m *Manager) List() []protocol.TunnelExposure {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.TunnelExposure, 0, len(m.exposures))
	for _, e := range m.exposures {
		out = append(out, e.snap)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Get returns one exposure.
func (m *Manager) Get(id string) (protocol.TunnelExposure, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exposures[id]
	if !ok {
		return protocol.TunnelExposure{}, false
	}
	return e.snap, true
}

func validTargetHost(host string) bool {
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t/\\?#@") {
		return false
	}
	if strings.HasPrefix(host, "[") || strings.HasSuffix(host, "]") {
		a, err := netip.ParseAddr(strings.Trim(host, "[]"))
		return err == nil && a.Is6()
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	return !strings.Contains(host, ":") && hostnameRe.MatchString(host)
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
	if ep := m.findExternal(provider); ep != nil {
		host := strings.TrimSpace(req.Host)
		if host == "" {
			host = "127.0.0.1"
		}
		if req.Port < 1 || req.Port > 65535 {
			return protocol.TunnelExposure{}, fmt.Errorf("invalid tunnel target port %d", req.Port)
		}
		id := req.ID
		if id == "" {
			id = ExposureID(provider, host, req.Port)
		}
		url, err := ep.Open(context.Background(), "http://"+net.JoinHostPort(host, strconv.Itoa(req.Port)))
		if err != nil {
			return protocol.TunnelExposure{}, err
		}
		now := time.Now().UTC()
		snap := protocol.TunnelExposure{ID: id, ProviderID: provider, Target: protocol.TunnelExposureTarget{Host: host, Port: req.Port, Label: req.Label, Slug: req.Slug}, URL: url, State: protocol.TunnelStateReady, CreatedAt: now, UpdatedAt: now}
		m.mu.Lock()
		m.exposures[id] = &exposure{snap: snap, cancel: func() { _ = ep.Close() }}
		m.mu.Unlock()
		m.emit(snap)
		return snap, nil
	}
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

	bin, ok := m.resolveBin(provider)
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

	select {
	case <-readyCh:
	case <-time.After(readyTimeout):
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
}

// --- Daemon tunnel API (one exposure of the daemon itself per provider) ---

func daemonExposureID(provider string) string { return "daemon:" + provider }

// Status returns the daemon exposure status for both built-in providers.
func (m *Manager) Status() []protocol.TunnelStatus {
	out := make([]protocol.TunnelStatus, 0, 2)
	for _, p := range []string{"cloudflared", "tailscale"} {
		_, installed := m.resolveBin(p)
		st := protocol.TunnelStatus{Provider: p, Installed: installed}
		if e, ok := m.Get(daemonExposureID(p)); ok {
			st.Running = e.State == protocol.TunnelStateReady || e.State == protocol.TunnelStateConnecting
			st.PublicURL = e.URL
			st.LocalAddr = "http://" + net.JoinHostPort(e.Target.Host, strconv.Itoa(e.Target.Port))
			st.Error = e.Error
			created := e.CreatedAt
			st.StartedAt = &created
		}
		out = append(out, st)
	}
	return append(out, m.externalStatus()...)
}

// Start exposes the daemon (localAddr such as "http://127.0.0.1:6767") through provider.
func (m *Manager) Start(provider, localAddr string) (protocol.TunnelStatus, error) {
	provider = normalizeProvider(provider)
	if ep := m.findExternal(provider); ep != nil {
		if !strings.HasPrefix(localAddr, "http://") && !strings.HasPrefix(localAddr, "https://") {
			localAddr = "http://" + localAddr
		}
		url, err := ep.Open(context.Background(), localAddr)
		if err != nil {
			return protocol.TunnelStatus{Provider: provider, Error: err.Error()}, err
		}
		now := time.Now().UTC()
		status := protocol.TunnelStatus{Provider: ep.ID(), Installed: true, Running: true, PublicURL: url, LocalAddr: localAddr, StartedAt: &now}
		st := m.ext()
		st.mu.Lock()
		st.running[strings.ToLower(provider)] = ep
		st.statusMap[strings.ToLower(provider)] = status
		st.mu.Unlock()
		return status, nil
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
	if _, installed := m.resolveBin(provider); !installed {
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
