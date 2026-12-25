package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkingSinceIsTheEarliestRunningTurn(t *testing.T) {
	at := func(m int) *time.Time { return new(time.Date(2026, 12, 4, 10, m, 0, 0, time.UTC)) }
	running := protocol.SessionStatusRunning
	sessions := []protocol.SessionSnapshot{
		{ID: "late", WorkspaceID: "ws", Status: running, TurnStartedAt: at(40)},
		{ID: "first", WorkspaceID: "ws", Status: running, TurnStartedAt: at(20)},
		{ID: "silent", WorkspaceID: "ws", Status: running},
		{ID: "archived", WorkspaceID: "ws", Status: running, TurnStartedAt: at(1), Archived: true},
		{ID: "waiting", WorkspaceID: "ws", Status: running, TurnStartedAt: at(2), PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "elsewhere", WorkspaceID: "other", Status: running, TurnStartedAt: at(3)},
		{ID: "older", WorkspaceID: "old-daemon", Status: running},
	}
	if got := WorkingSince(sessions, "ws"); !got.Equal(*at(20)) {
		t.Fatalf("working since %v, want %v", got, *at(20))
	}
	if got := WorkingSince(sessions, "old-daemon"); !got.IsZero() {
		t.Fatalf("a host that does not say when its turn started works since %v", got)
	}
}

func TestHostTimeFollowsAHostWhoseClockIsOff(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	clock := core.NewManualClock(now)
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}, Clock: clock})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot{{ID: "a", Sequence: 5}}, nil), hostAhead: core.NewSignal(cx, time.Duration(0))}
	push := func(id string, sequence int64, updated time.Time) time.Duration {
		s.noteHostClock(protocol.SessionSnapshot{ID: id, Sequence: sequence, UpdatedAt: updated})
		return s.HostTime(now).Sub(now)
	}
	if got := push("a", 6, now.Add(-2*time.Second)); got != 0 {
		t.Fatalf("a message two seconds late moved the host's clock by %v", got)
	}
	if got := push("a", 5, now.Add(-time.Hour)); got != 0 {
		t.Fatalf("a snapshot sent again moved the host's clock by %v", got)
	}
	if got := push("new", 7, now.Add(-time.Hour)); got != 0 {
		t.Fatalf("an unknown session moved the host's clock by %v", got)
	}
	if got := push("a", 8, now.Add(-10*time.Minute)); got != -10*time.Minute {
		t.Fatalf("a host ten minutes behind is %v ahead", got)
	}
	if got := push("a", 9, now.Add(-10*time.Minute-time.Second)); got != -10*time.Minute {
		t.Fatalf("a second of delay moved the host's clock to %v", got)
	}
	if got := push("a", 10, now); got != 0 {
		t.Fatalf("a host that set its clock is %v ahead", got)
	}
}

func TestWorkspaceActivity(t *testing.T) {
	session := func(kind protocol.ActivityKind) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{WorkspaceID: "ws", Status: protocol.SessionStatusRunning, Activity: kind}
	}
	parent := protocol.SessionSnapshot{WorkspaceID: "ws", Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{SessionIDs: []string{"child"}}}
	archived, elsewhere, asking := session(protocol.ActivityTesting), session(protocol.ActivityTesting), session(protocol.ActivityTesting)
	archived.Archived = true
	elsewhere.WorkspaceID = "other"
	asking.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p"}}
	for name, tc := range map[string]struct {
		sessions []protocol.SessionSnapshot
		want     protocol.ActivityKind
	}{
		"the most telling one":         {[]protocol.SessionSnapshot{session(protocol.ActivityReading), session(protocol.ActivityTesting), session("")}, protocol.ActivityTesting},
		"a parent waits for its child": {[]protocol.SessionSnapshot{parent, session(protocol.ActivityReading)}, protocol.ActivityReading},
		"its child only thinks":        {[]protocol.SessionSnapshot{parent, session("")}, protocol.ActivityWorking},
		"all wait":                     {[]protocol.SessionSnapshot{parent, session(protocol.ActivityWaiting)}, protocol.ActivityWaiting},
		"others do not count":          {[]protocol.SessionSnapshot{archived, elsewhere, asking}, protocol.ActivityIdle},
		"nothing runs":                 {nil, protocol.ActivityIdle},
	} {
		if got := WorkspaceActivity(tc.sessions, "ws"); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
