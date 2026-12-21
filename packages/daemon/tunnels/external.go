//go:build !js

package tunnels

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExternalProvider is a tunnel provider contributed outside this package, such as by a plugin process.
type ExternalProvider interface {
	ID() string
	Open(ctx context.Context, target string) (string, error)
	Close() error
}

type externalState struct {
	mu        sync.Mutex
	list      func() []ExternalProvider
	running   map[string]ExternalProvider
	statusMap map[string]protocol.TunnelStatus
}

func (m *Manager) ext() *externalState {
	m.extOnce.Do(func() {
		m.external = &externalState{running: map[string]ExternalProvider{}, statusMap: map[string]protocol.TunnelStatus{}}
	})
	return m.external
}

// SetExternalProviders installs the source of plugin-contributed tunnel providers.
func (m *Manager) SetExternalProviders(list func() []ExternalProvider) {
	st := m.ext()
	st.mu.Lock()
	st.list = list
	st.mu.Unlock()
}

func (m *Manager) findExternal(id string) ExternalProvider {
	st := m.ext()
	st.mu.Lock()
	list := st.list
	st.mu.Unlock()
	if list == nil {
		return nil
	}
	for _, p := range list() {
		if strings.EqualFold(p.ID(), id) {
			return p
		}
	}
	return nil
}

func (m *Manager) startExternal(p ExternalProvider, localAddr string) (protocol.TunnelStatus, error) {
	_ = m.stopExternal(strings.ToLower(p.ID()))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	url, err := p.Open(ctx, localAddr)
	if err != nil {
		return protocol.TunnelStatus{Provider: p.ID(), Installed: true, Error: err.Error()}, err
	}
	now := time.Now().UTC()
	status := protocol.TunnelStatus{Provider: p.ID(), Installed: true, Running: true, PublicURL: url, LocalAddr: localAddr, StartedAt: &now}
	st := m.ext()
	st.mu.Lock()
	st.running[strings.ToLower(p.ID())] = p
	st.statusMap[strings.ToLower(p.ID())] = status
	st.mu.Unlock()
	return status, nil
}

// stopExternal closes a running plugin tunnel; it reports false when provider is not one.
func (m *Manager) stopExternal(provider string) bool {
	st := m.ext()
	st.mu.Lock()
	p := st.running[provider]
	delete(st.running, provider)
	delete(st.statusMap, provider)
	st.mu.Unlock()
	if p == nil {
		return false
	}
	_ = p.Close()
	return true
}

// externalStatus lists every plugin tunnel provider, running or not.
func (m *Manager) externalStatus() []protocol.TunnelStatus {
	st := m.ext()
	st.mu.Lock()
	list := st.list
	st.mu.Unlock()
	if list == nil {
		return nil
	}
	var out []protocol.TunnelStatus
	for _, p := range list() {
		st.mu.Lock()
		s, ok := st.statusMap[strings.ToLower(p.ID())]
		st.mu.Unlock()
		if !ok {
			s = protocol.TunnelStatus{Provider: p.ID(), Installed: true}
		}
		out = append(out, s)
	}
	return out
}

func (m *Manager) closeExternals() {
	st := m.ext()
	st.mu.Lock()
	ids := make([]string, 0, len(st.running))
	for id := range st.running {
		ids = append(ids, id)
	}
	st.mu.Unlock()
	for _, id := range ids {
		m.stopExternal(id)
	}
}
