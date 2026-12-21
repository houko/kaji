//go:build !js

package agent

import "github.com/yldm-ai/kaji/packages/daemon/usage"

type usageObserverFunc func(agentID string, obs usage.Observation)

// SetUsageObserver registers the callback that receives account usage a running agent's provider observed in its stream (Claude rate_limit_event, Codex account/rateLimits/updated).
func (m *Manager) SetUsageObserver(fn func(agentID string, obs usage.Observation)) {
	m.mu.Lock()
	m.usageObserver = fn
	m.mu.Unlock()
}

// OnUsageObserved implements providers.UsageObserverSink.
func (s *managerSink) OnUsageObserved(obs usage.Observation) {
	s.observeUsageWindows(obs.Windows)
	s.mgr.mu.RLock()
	fn := s.mgr.usageObserver
	s.mgr.mu.RUnlock()
	if fn != nil {
		fn(s.agentID, obs)
	}
}
