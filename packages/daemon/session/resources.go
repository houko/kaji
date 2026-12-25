//go:build !js

package session

import "fmt"

// StopRuntime ends every process a session runs (the resource manager's End): it aborts the running turn and closes the provider's long-lived session. The session and its history stay; its next message starts a fresh harness.
func (m *Manager) StopRuntime(sessionID string) error {
	snap, ok := m.Get(sessionID)
	if !ok {
		return fmt.Errorf("session %q not found", sessionID)
	}
	if err := m.Abort(sessionID); err != nil {
		return err
	}
	m.releaseProviderSession(sessionID, snap.Provider)
	return nil
}
