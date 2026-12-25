//go:build !js

package session

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startActivityTurn opens a turn whose tool calls the test makes itself, and returns the activities pushed to the clients.
func startActivityTurn(t *testing.T, mgr *Manager) (id string, sink providers.EventSink, end func(providers.TurnResult, error), pushed chan protocol.ActivityKind) {
	t.Helper()
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	_, sink, end, ok := mgr.startAutonomousTurn(ag.ID, "turn-1")
	if !ok {
		t.Fatal("the turn did not start")
	}
	pushed = make(chan protocol.ActivityKind, 100)
	last := protocol.ActivityWorking
	t.Cleanup(mgr.Subscribe("activity-test", Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if kind := protocol.SessionActivity(a); kind != last {
			last = kind
			pushed <- kind
		}
	}}))
	return ag.ID, sink, end, pushed
}

func wantActivity(t *testing.T, pushed <-chan protocol.ActivityKind, want protocol.ActivityKind) {
	t.Helper()
	select {
	case got := <-pushed:
		if got != want {
			t.Fatalf("clients were told %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("clients were not told %q", want)
	}
}

func shell(command string) *protocol.ToolCallDetail {
	return &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command}
}

func TestActivityFollowsTheToolCalls(t *testing.T) {
	mgr := newOpsTestManager(t)
	mgr.activityLinger = 50 * time.Millisecond
	id, sink, end, pushed := startActivityTurn(t, mgr)

	sink.OnToolCallStart("edit", "Edit", &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "main.go"})
	wantActivity(t, pushed, protocol.ActivityWriting)
	sink.OnToolCallUpdate("edit", protocol.ToolCallCompleted, nil)
	wantActivity(t, pushed, protocol.ActivityWorking)

	// Of calls that run together the most telling one shows, and what is left when it ends.
	sink.OnToolCallStart("push", "Bash", shell("git push"))
	wantActivity(t, pushed, protocol.ActivityCommand)
	sink.OnToolCallStart("test", "Bash", shell("go test ./..."))
	wantActivity(t, pushed, protocol.ActivityTesting)
	sink.OnToolCallUpdate("test", protocol.ToolCallFailed, nil)
	wantActivity(t, pushed, protocol.ActivityCommand)

	end(providers.TurnResult{}, nil)
	wantActivity(t, pushed, protocol.ActivityIdle)
	if a, _ := mgr.Get(id); a.Activity != "" {
		t.Fatalf("the turn ended but its activity is still %q", a.Activity)
	}
}

func TestActivityStaysBetweenQuickCalls(t *testing.T) {
	mgr := newOpsTestManager(t)
	mgr.activityLinger = time.Hour
	id, sink, end, pushed := startActivityTurn(t, mgr)
	for _, call := range []string{"a", "b", "c"} {
		sink.OnToolCallStart(call, "Read", &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: call})
		sink.OnToolCallUpdate(call, protocol.ToolCallCompleted, nil)
	}
	wantActivity(t, pushed, protocol.ActivityReading)
	if len(pushed) != 0 {
		t.Fatalf("quick calls told the clients %d more changes", len(pushed))
	}

	// A call reported once its turn is over does not bring an activity back.
	end(providers.TurnResult{}, nil)
	wantActivity(t, pushed, protocol.ActivityIdle)
	sink.OnToolCallStart("late", "Bash", shell("go test ./..."))
	if a, _ := mgr.Get(id); a.Activity != "" {
		t.Fatalf("a late call left the activity %q", a.Activity)
	}
}

// Clients sort by UpdatedAt, so a session that turns to something else must not move in their lists.
func TestActivityKeepsTheSessionsPlace(t *testing.T) {
	mgr := newOpsTestManager(t)
	mgr.activityLinger = time.Millisecond
	id, sink, end, pushed := startActivityTurn(t, mgr)
	before, _ := mgr.Get(id)
	updates := make(chan protocol.SessionSnapshot, 100)
	t.Cleanup(mgr.Subscribe("place-test", Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) { updates <- a }}))

	sink.OnToolCallStart("test", "Bash", shell("go test ./..."))
	wantActivity(t, pushed, protocol.ActivityTesting)
	sink.OnToolCallUpdate("test", protocol.ToolCallCompleted, nil)
	wantActivity(t, pushed, protocol.ActivityWorking)

	for _, want := range []protocol.ActivityKind{protocol.ActivityTesting, ""} {
		select {
		case a := <-updates:
			if a.Activity != want {
				t.Fatalf("clients were told %q, want %q", a.Activity, want)
			}
			if !a.UpdatedAt.Equal(before.UpdatedAt) || a.Sequence != before.Sequence {
				t.Fatalf("activity %q moved the session from %v (#%d) to %v (#%d)", want, before.UpdatedAt, before.Sequence, a.UpdatedAt, a.Sequence)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("clients were not told %q", want)
		}
	}
	end(providers.TurnResult{}, nil)
}

// The command may reach the daemon only after the call started.
func TestActivityReadsALateCommand(t *testing.T) {
	mgr := newOpsTestManager(t)
	_, sink, end, pushed := startActivityTurn(t, mgr)
	sink.OnToolCallStart("call", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell})
	wantActivity(t, pushed, protocol.ActivityCommand)
	sink.OnToolCallUpdate("call", protocol.ToolCallRunning, shell("go build ./..."))
	wantActivity(t, pushed, protocol.ActivityBuilding)
	end(providers.TurnResult{}, nil)
}

func TestActivityDoesNotSurviveRestart(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "demo", Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", Activity: protocol.ActivityTesting}); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := mgr.Get("se-1"); a.Activity != "" {
		t.Fatalf("after the restart the activity is %q", a.Activity)
	}
}
