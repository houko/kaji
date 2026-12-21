//go:build !js

package terminal

import "github.com/yldm-ai/kaji/packages/protocol"

// TerminalProcess is a live terminal and its shell's PID.
type TerminalProcess struct {
	Info protocol.TerminalInfo
	PID  int
}

// Processes lists live terminals whose shell PID is known, for resource sampling.
func (m *Manager) Processes() []TerminalProcess {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TerminalProcess, 0, len(m.sessions))
	for _, s := range m.sessions {
		s.mu.Lock()
		info, closed, pid := s.info, s.closed, 0
		if s.proc != nil {
			pid = s.proc.PID
		}
		s.mu.Unlock()
		if closed || pid <= 0 {
			continue
		}
		out = append(out, TerminalProcess{Info: info, PID: pid})
	}
	return out
}
