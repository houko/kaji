//go:build !js

package scripts

import "github.com/yldm-ai/kaji/packages/protocol"

// Running lists the scripts whose process is running, for resource sampling; each runs in its own process group led by status.PID.
func (m *Manager) Running() []protocol.ScriptStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]protocol.ScriptStatus, 0, len(m.running))
	for _, rs := range m.running {
		rs.mu.Lock()
		st := rs.status
		if rs.tailDirty && st.Running && st.PID > 0 {
			st.OutputTail = m.outputTail(rs)
			rs.status.OutputTail = st.OutputTail
			rs.tailDirty = false
		}
		rs.mu.Unlock()
		if st.Running && st.PID > 0 {
			out = append(out, st)
		}
	}
	return out
}
