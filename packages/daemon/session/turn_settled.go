//go:build !js

package session

import "github.com/yldm-ai/kaji/packages/protocol"

// TurnSettled reports a turn that ended: Session is the settled snapshot, Failed a turn that errored (not a cancel), Canceled a stopped turn, and Continues that queued input or a goal turn follows at once, so the session is not done.
type TurnSettled struct {
	Usage     *protocol.SessionUsage
	Session   protocol.SessionSnapshot
	TurnID    string
	Failed    bool
	Canceled  bool
	Continues bool
}

func (m *Manager) broadcastTurnSettled(ev TurnSettled) {
	ls := m.listenerSnap.Load()
	if ls == nil || len(ls.onTurnSettled) == 0 {
		return
	}
	for _, fn := range ls.onTurnSettled {
		fn(ev)
	}
}

// TakeCutTurns returns the turns that ended with the previous daemon and are not continued, as failed ones, and forgets them. They were settled while the manager was made, before anyone could listen.
func (m *Manager) TakeCutTurns() []TurnSettled {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TurnSettled, len(m.cutTurns))
	for i, a := range m.cutTurns {
		out[i] = TurnSettled{Session: a, Failed: true}
	}
	m.cutTurns = nil
	return out
}
