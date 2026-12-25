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
	if st := m.external.Load(); st != nil {
		return st
	}
	st := &externalState{running: map[string]ExternalProvider{}, statusMap: map[string]protocol.TunnelStatus{}}
	if m.external.CompareAndSwap(nil, st) {
		return st
	}
	return m.external.Load()
}

// SetExternalProviders installs the source of plugin-contributed tunnel providers.
func (m *Manager) SetExternalProviders(list func() []ExternalProvider) {
	st := m.ext()
	st.mu.Lock()
	st.list = list
	st.mu.Unlock()
}

func (m *Manager) findExternal(id string) ExternalProvider {
	st := m.external.Load()
	if st == nil {
		return nil
	}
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
	key := strings.ToLower(p.ID())
	st.running[key] = p
	st.statusMap[key] = status
	st.mu.Unlock()
	return status, nil
}

// stopExternal closes a running plugin tunnel; it reports false when provider is not one.
func (m *Manager) stopExternal(provider string) bool {
	st := m.external.Load()
	if st == nil {
		return false
	}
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
	st := m.external.Load()
	if st == nil {
		return nil
	}
	st.mu.Lock()
	list := st.list
	st.mu.Unlock()
	if list == nil {
		return nil
	}
	providers := list()
	if len(providers) == 0 {
		return nil
	}
	out := make([]protocol.TunnelStatus, 0, len(providers))
	st.mu.Lock()
	for _, p := range providers {
		s, ok := st.statusMap[strings.ToLower(p.ID())]
		if !ok {
			s = protocol.TunnelStatus{Provider: p.ID(), Installed: true}
		}
		out = append(out, s)
	}
	st.mu.Unlock()
	return out
}

func (m *Manager) closeExternals() {
	st := m.external.Load()
	if st == nil {
		return
	}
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
