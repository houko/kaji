//go:build !js

package tunnels

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

var (
	cloudflareURLRe = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	httpsURLRe      = regexp.MustCompile(`https://[a-zA-Z0-9.-]+(?::\d+)?(?:/[^\s]*)?`)
)

type runningTunnel struct {
	status protocol.TunnelStatus
	cancel context.CancelFunc
	cmd    *exec.Cmd
}

// Manager supervises `cloudflared` and `tailscale` funnel processes exposing local ports over HTTPS.
type Manager struct {
	mu      sync.Mutex
	active  map[string]*runningTunnel
	binPath map[string]string

	extOnce  sync.Once
	external *externalState
}

func NewManager() *Manager {
	return &Manager{
		active:  make(map[string]*runningTunnel),
		binPath: make(map[string]string),
	}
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

func (m *Manager) resolveBin(provider string) (string, bool) {
	m.mu.Lock()
	override := m.binPath[provider]
	m.mu.Unlock()
	if override != "" {
		if p, err := exec.LookPath(override); err == nil {
			return p, true
		}
	}
	cmdName := provider
	if provider == "tailscale-funnel" {
		cmdName = "tailscale"
	}
	p, err := exec.LookPath(cmdName)
	return p, err == nil
}

// Status returns status for both cloudflared and tailscale tunnel providers.
func (m *Manager) Status() []protocol.TunnelStatus {
	providers := []string{"cloudflared", "tailscale"}
	out := make([]protocol.TunnelStatus, 0, len(providers))
	for _, p := range providers {
		_, installed := m.resolveBin(p)
		m.mu.Lock()
		rt := m.active[p]
		m.mu.Unlock()
		if rt != nil {
			st := rt.status
			st.Installed = installed
			out = append(out, st)
		} else {
			out = append(out, protocol.TunnelStatus{
				Provider:  p,
				Installed: installed,
				Running:   false,
			})
		}
	}
	return append(out, m.externalStatus()...)
}

// Start launches a cloudflared or tailscale funnel targeting localAddr (e.g. "http://127.0.0.1:6767").
func (m *Manager) Start(provider, localAddr string) (protocol.TunnelStatus, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "tailscale-funnel" {
		provider = "tailscale"
	}
	if p := m.findExternal(provider); p != nil && provider != "cloudflared" && provider != "tailscale" {
		if !strings.HasPrefix(localAddr, "http://") && !strings.HasPrefix(localAddr, "https://") {
			localAddr = "http://" + localAddr
		}
		return m.startExternal(p, localAddr)
	}
	if provider != "cloudflared" && provider != "tailscale" {
		return protocol.TunnelStatus{}, fmt.Errorf("unsupported tunnel provider %q (use cloudflared or tailscale)", provider)
	}
	if !strings.HasPrefix(localAddr, "http://") && !strings.HasPrefix(localAddr, "https://") {
		localAddr = "http://" + localAddr
	}
	bin, ok := m.resolveBin(provider)
	if !ok {
		return protocol.TunnelStatus{Provider: provider, Installed: false, Error: provider + " binary not found on PATH"}, fmt.Errorf("%s CLI not found on PATH", provider)
	}

	_ = m.Stop(provider)

	ctx, cancel := context.WithCancel(context.Background())
	var args []string
	if provider == "cloudflared" {
		args = []string{"tunnel", "--no-autoupdate", "--url", localAddr}
	} else {
		args = []string{"funnel", "--https=443", localAddr}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return protocol.TunnelStatus{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return protocol.TunnelStatus{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return protocol.TunnelStatus{}, err
	}

	now := time.Now().UTC()
	rt := &runningTunnel{
		status: protocol.TunnelStatus{
			Provider:  provider,
			Installed: true,
			Running:   true,
			LocalAddr: localAddr,
			StartedAt: &now,
		},
		cancel: cancel,
		cmd:    cmd,
	}
	m.mu.Lock()
	m.active[provider] = rt
	m.mu.Unlock()

	urlCh := make(chan string, 1)
	scan := func(s *bufio.Scanner) {
		for s.Scan() {
			line := s.Text()
			var found string
			if provider == "cloudflared" {
				found = cloudflareURLRe.FindString(line)
			} else {
				found = httpsURLRe.FindString(line)
			}
			if found != "" {
				m.mu.Lock()
				if m.active[provider] == rt {
					rt.status.PublicURL = found
				}
				m.mu.Unlock()
				select {
				case urlCh <- found:
				default:
				}
			}
		}
	}
	go scan(bufio.NewScanner(stdout))
	go scan(bufio.NewScanner(stderr))
	go func() {
		err := cmd.Wait()
		m.mu.Lock()
		if m.active[provider] == rt {
			rt.status.Running = false
			if err != nil && ctx.Err() == nil {
				rt.status.Error = err.Error()
			}
		}
		m.mu.Unlock()
	}()

	// Wait briefly (up to 6s) for the public HTTPS URL to appear.
	select {
	case <-urlCh:
	case <-time.After(6 * time.Second):
	}

	m.mu.Lock()
	st := rt.status
	m.mu.Unlock()
	return st, nil
}

// Stop terminates an active tunnel provider.
func (m *Manager) Stop(provider string) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "tailscale-funnel" {
		provider = "tailscale"
	}
	if m.stopExternal(provider) {
		return nil
	}
	m.mu.Lock()
	rt, ok := m.active[provider]
	delete(m.active, provider)
	m.mu.Unlock()
	if !ok || rt == nil {
		return errors.New("tunnel not running")
	}
	rt.cancel()
	if rt.cmd != nil && rt.cmd.Process != nil {
		_ = rt.cmd.Process.Kill()
	}
	return nil
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	keys := make([]string, 0, len(m.active))
	for k := range m.active {
		keys = append(keys, k)
	}
	m.mu.Unlock()
	for _, k := range keys {
		_ = m.Stop(k)
	}
	m.closeExternals()
}
