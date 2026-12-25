//go:build !js

package session

import (
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// activityLinger is how long a turn still shows what its last tool call did. Most calls take a moment, and without it the activity would flicker between them and the model's thinking.
const activityLinger = 5 * time.Second

// noteCallLocked follows the calls that run at the same time and shows the most telling one. The caller holds s.mu, which keeps an update from reaching the clients after the one that ends the turn.
func (s *managerSink) noteCallLocked(item protocol.TimelineItem) {
	delete(s.doing, item.CallID)
	if item.ToolStatus == protocol.ToolCallRunning || item.ToolStatus == protocol.ToolCallWaiting {
		if kind := callActivity(item.ToolName, item.Detail); kind != "" {
			if s.doing == nil {
				s.doing = make(map[string]protocol.ActivityKind)
			}
			s.doing[item.CallID] = kind
		}
	}
	if s.lingerTimer != nil {
		s.lingerTimer.Stop()
	}
	if kind := s.doingNowLocked(); kind != "" {
		s.mgr.setActivity(s.la, s.turnID, kind)
		return
	}
	s.lingerTimer = time.AfterFunc(s.mgr.activityLinger, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.over && s.doingNowLocked() == "" {
			s.mgr.setActivity(s.la, s.turnID, "")
		}
	})
}

func (s *managerSink) doingNowLocked() protocol.ActivityKind {
	var kind protocol.ActivityKind
	for _, k := range s.doing {
		kind = protocol.MoreTelling(kind, k)
	}
	return kind
}

// setActivity records what turn turnID does and tells the clients when that changed. A turn that is over changes nothing. It does not save the session: a restart clears the activity anyway, and a new UpdatedAt every few seconds would reorder the lists that clients sort by it. Sequence stays too, since clients read the host's clock from the UpdatedAt of a newer one.
func (m *Manager) setActivity(la *liveSession, turnID string, kind protocol.ActivityKind) {
	la.mu.Lock()
	if la.deleted || turnID == "" || la.snap.ActiveTurnID != turnID || la.snap.Activity == kind {
		la.mu.Unlock()
		return
	}
	la.snap.Activity = kind
	snap := la.snap
	la.mu.Unlock()
	m.broadcastUpdate(snap)
}
