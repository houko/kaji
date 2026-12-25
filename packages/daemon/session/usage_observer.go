//go:build !js

package session

import "github.com/yldm-ai/kaji/packages/daemon/usage"

type usageObserverFunc func(sessionID string, obs usage.Observation)

// SetUsageObserver registers the callback that receives account usage a running session's provider observed in its stream (Claude rate_limit_event, Codex account/rateLimits/updated).
func (m *Manager) SetUsageObserver(fn func(sessionID string, obs usage.Observation)) {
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
		fn(s.sessionID, obs)
	}
}
