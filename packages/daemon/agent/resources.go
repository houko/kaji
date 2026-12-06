//go:build !js

package agent

import "fmt"

// StopRuntime ends every process an agent runs (the resource manager's End): it aborts the running turn and closes the provider's long-lived session. The agent and its history stay; its next message starts a fresh harness.
func (m *Manager) StopRuntime(agentID string) error {
	snap, ok := m.Get(agentID)
	if !ok {
		return fmt.Errorf("agent %q not found", agentID)
	}
	if err := m.Abort(agentID); err != nil {
		return err
	}
	m.releaseProviderSession(agentID, snap.Provider)
	return nil
}
