package state

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostClockSlack is how far a time of the active host may be off before it counts as its clock being wrong and not as the message being late.
const hostClockSlack = 5 * time.Second

// noteHostClock compares the active host's clock with this device's by snapshot a, which the host just pushed. Only a newer snapshot of a known agent tells the time, as the host saved it a moment ago: one it sends again carries an old UpdatedAt.
func (s *AppState) noteHostClock(a protocol.AgentSnapshot) {
	if !slices.ContainsFunc(s.Agents.GetUntracked(), func(known protocol.AgentSnapshot) bool { return known.ID == a.ID && known.Sequence < a.Sequence }) {
		return
	}
	if ahead := a.UpdatedAt.Sub(s.Scope.WallTime()); (ahead - s.hostAhead.GetUntracked()).Abs() > hostClockSlack {
		s.hostAhead.Set(ahead)
	}
}

// HostTime is this device's time now on the active host's clock, which the times in its snapshots are on (tracked).
func (s *AppState) HostTime(now time.Time) time.Time { return now.Add(s.hostAhead.Get()) }

// WorkspaceActivity is the most telling of what the working agents of workspace wsID do. It is waiting only when none of them does anything else, since an agent often waits for another one in its workspace.
func WorkspaceActivity(agents []protocol.AgentSnapshot, wsID string) protocol.ActivityKind {
	kind, waits := protocol.ActivityIdle, false
	for _, a := range agents {
		if a.WorkspaceID != wsID || AgentAttention(a) != AttentionWorking {
			continue
		}
		if k := protocol.AgentActivity(a); k == protocol.ActivityWaiting {
			waits = true
		} else {
			kind = protocol.MoreTelling(kind, k)
		}
	}
	if waits && kind == protocol.ActivityIdle {
		return protocol.ActivityWaiting
	}
	return kind
}

// WorkingSince is when the longest running turn of workspace wsID started, on its host's clock, zero when no agent says.
func WorkingSince(agents []protocol.AgentSnapshot, wsID string) time.Time {
	var since time.Time
	for _, a := range agents {
		if a.WorkspaceID != wsID || a.Archived || a.TurnStartedAt == nil || AgentAttention(a) != AttentionWorking {
			continue
		}
		if since.IsZero() || a.TurnStartedAt.Before(since) {
			since = *a.TurnStartedAt
		}
	}
	return since
}
