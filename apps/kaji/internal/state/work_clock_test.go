//go:build !js

package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A workspace keeps its place among those at work when its session's turn ends and only a subagent goes on, and when the next turn follows; once nothing works its next turn is new work.
func TestWorkingRowKeepsItsPlaceBetweenTurns(t *testing.T) {
	now := time.Now().UTC()
	at := func(m int) *time.Time { v := now.Add(time.Duration(m) * time.Minute); return &v }
	running := func(ws string, started *time.Time) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "session-" + ws, WorkspaceID: ws, Status: protocol.SessionStatusRunning, CreatedAt: *at(-600), UpdatedAt: now, TurnStartedAt: started}
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	s.Workspaces.Set([]protocol.Workspace{{ID: "first", CreatedAt: *at(-700)}, {ID: "lead", CreatedAt: *at(-800)}, {ID: "last", CreatedAt: *at(-900)}})
	check := func(when string, lead protocol.SessionSnapshot, want ...string) {
		t.Helper()
		s.Sessions.Set([]protocol.SessionSnapshot{running("first", at(-30)), lead, running("last", at(-10))})
		app.Settle()
		if got := sectionIDs(s.Shell.InboxSections())[InboxWorking]; !slices.Equal(got, want) {
			t.Errorf("%s: the sidebar shows %v, want %v", when, got, want)
		}
		if got := rankedKeys(s.Home.ranking.Get()); !slices.Equal(got[:len(want)], want) {
			t.Errorf("%s: Home ranks %v, want %v", when, got, want)
		}
	}
	lead := running("lead", at(-20))
	check("its turn", lead, "last", "lead", "first")
	waits := lead
	waits.Status, waits.TurnStartedAt = protocol.SessionStatusIdle, nil
	waits.ProviderSubagents = []protocol.ProviderSubagent{{ID: "sub", Status: protocol.ProviderSubagentRunning, Background: true}}
	check("its subagent alone", waits, "last", "lead", "first")
	check("its next turn", running("lead", at(-1)), "last", "lead", "first")
	idle := lead
	idle.Status, idle.TurnStartedAt = protocol.SessionStatusIdle, nil
	check("nothing at work", idle, "last", "first")
	check("new work", running("lead", at(-1)), "lead", "last", "first")
}

// Work that ended while neither the status list nor Home showed, as on a phone that groups by project, does not lend its place to the workspace's next turn.
func TestWorkThatEndedUnseenBeginsAnew(t *testing.T) {
	now := time.Now().UTC()
	at := func(m int) *time.Time { v := now.Add(time.Duration(m) * time.Minute); return &v }
	running := func(ws string, started *time.Time) protocol.SessionSnapshot {
		return protocol.SessionSnapshot{ID: "session-" + ws, WorkspaceID: ws, Status: protocol.SessionStatusRunning, CreatedAt: *at(-600), UpdatedAt: now, TurnStartedAt: started}
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	s.Workspaces.Set([]protocol.Workspace{{ID: "again", CreatedAt: *at(-800)}, {ID: "other", CreatedAt: *at(-900)}})
	set := func(again protocol.SessionSnapshot) {
		s.Sessions.Set([]protocol.SessionSnapshot{again, running("other", at(-10))})
		app.Settle()
	}
	set(running("again", at(-20)))
	if got := sectionIDs(s.Shell.InboxSections())[InboxWorking]; !slices.Equal(got, []string{"other", "again"}) {
		t.Fatalf("at first the sidebar shows %v", got)
	}
	idle := running("again", nil)
	idle.Status = protocol.SessionStatusIdle
	set(idle)
	set(running("again", at(-1)))
	if got := sectionIDs(s.Shell.InboxSections())[InboxWorking]; !slices.Equal(got, []string{"again", "other"}) {
		t.Errorf("after an end that no list showed the sidebar shows %v, want the new turn on top", got)
	}
}
