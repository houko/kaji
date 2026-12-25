package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkingSinceIsTheEarliestRunningTurn(t *testing.T) {
	at := func(m int) *time.Time { return new(time.Date(2026, 12, 4, 10, m, 0, 0, time.UTC)) }
	running := protocol.AgentStatusRunning
	agents := []protocol.AgentSnapshot{
		{ID: "late", WorkspaceID: "ws", Status: running, TurnStartedAt: at(40)},
		{ID: "first", WorkspaceID: "ws", Status: running, TurnStartedAt: at(20)},
		{ID: "silent", WorkspaceID: "ws", Status: running},
		{ID: "archived", WorkspaceID: "ws", Status: running, TurnStartedAt: at(1), Archived: true},
		{ID: "waiting", WorkspaceID: "ws", Status: running, TurnStartedAt: at(2), PendingPermissions: []protocol.AgentPermissionRequest{{ID: "p"}}},
		{ID: "elsewhere", WorkspaceID: "other", Status: running, TurnStartedAt: at(3)},
		{ID: "older", WorkspaceID: "old-daemon", Status: running},
	}
	if got := WorkingSince(agents, "ws"); !got.Equal(*at(20)) {
		t.Fatalf("working since %v, want %v", got, *at(20))
	}
	if got := WorkingSince(agents, "old-daemon"); !got.IsZero() {
		t.Fatalf("a host that does not say when its turn started works since %v", got)
	}
}

func TestHostTimeFollowsAHostWhoseClockIsOff(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	clock := core.NewManualClock(now)
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}, Clock: clock})
	s := &AppState{Scope: cx, Agents: core.NewSignalFunc(cx, []protocol.AgentSnapshot{{ID: "a", Sequence: 5}}, nil), hostAhead: core.NewSignal(cx, time.Duration(0))}
	push := func(id string, sequence int64, updated time.Time) time.Duration {
		s.noteHostClock(protocol.AgentSnapshot{ID: id, Sequence: sequence, UpdatedAt: updated})
		return s.HostTime(now).Sub(now)
	}
	if got := push("a", 6, now.Add(-2*time.Second)); got != 0 {
		t.Fatalf("a message two seconds late moved the host's clock by %v", got)
	}
	if got := push("a", 5, now.Add(-time.Hour)); got != 0 {
		t.Fatalf("a snapshot sent again moved the host's clock by %v", got)
	}
	if got := push("new", 7, now.Add(-time.Hour)); got != 0 {
		t.Fatalf("an unknown agent moved the host's clock by %v", got)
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
	agent := func(kind protocol.ActivityKind) protocol.AgentSnapshot {
		return protocol.AgentSnapshot{WorkspaceID: "ws", Status: protocol.AgentStatusRunning, Activity: kind}
	}
	parent := protocol.AgentSnapshot{WorkspaceID: "ws", Status: protocol.AgentStatusIdle, WaitingOn: &protocol.AgentWaitingOn{AgentIDs: []string{"child"}}}
	archived, elsewhere, asking := agent(protocol.ActivityTesting), agent(protocol.ActivityTesting), agent(protocol.ActivityTesting)
	archived.Archived = true
	elsewhere.WorkspaceID = "other"
	asking.PendingPermissions = []protocol.AgentPermissionRequest{{ID: "p"}}
	for name, tc := range map[string]struct {
		agents []protocol.AgentSnapshot
		want   protocol.ActivityKind
	}{
		"the most telling one":         {[]protocol.AgentSnapshot{agent(protocol.ActivityReading), agent(protocol.ActivityTesting), agent("")}, protocol.ActivityTesting},
		"a parent waits for its child": {[]protocol.AgentSnapshot{parent, agent(protocol.ActivityReading)}, protocol.ActivityReading},
		"its child only thinks":        {[]protocol.AgentSnapshot{parent, agent("")}, protocol.ActivityWorking},
		"all wait":                     {[]protocol.AgentSnapshot{parent, agent(protocol.ActivityWaiting)}, protocol.ActivityWaiting},
		"others do not count":          {[]protocol.AgentSnapshot{archived, elsewhere, asking}, protocol.ActivityIdle},
		"nothing runs":                 {nil, protocol.ActivityIdle},
	} {
		if got := WorkspaceActivity(tc.agents, "ws"); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
