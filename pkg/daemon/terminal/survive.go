//go:build !js

package terminal

// SurvivesRestart reports whether new terminals run in detached PTY workers, so they outlive a daemon restart.
func (m *Manager) SurvivesRestart() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return detachedWorkersSupported && m.workerBin != "" && m.stateDir != ""
}
