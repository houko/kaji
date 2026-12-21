//go:build !js

package agent

import "github.com/yldm-ai/kaji/packages/protocol"

// TurnSettled reports a turn that ended: Agent is the settled snapshot, Failed a turn that errored (not a cancel), Canceled a stopped turn, and Continues that queued input or a goal turn follows at once, so the agent is not done.
type TurnSettled struct {
	Usage     *protocol.AgentUsage
	Agent     protocol.AgentSnapshot
	TurnID    string
	Failed    bool
	Canceled  bool
	Continues bool
}

func (m *Manager) broadcastTurnSettled(ev TurnSettled) {
	m.mu.RLock()
	ls := make([]Listener, 0, len(m.listeners))
	for _, l := range m.listeners {
		if l.OnTurnSettled != nil {
			ls = append(ls, l)
		}
	}
	m.mu.RUnlock()
	for _, l := range ls {
		l.OnTurnSettled(ev)
	}
}
