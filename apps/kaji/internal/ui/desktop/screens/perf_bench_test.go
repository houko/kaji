//go:build !js

package screens

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedFleetBenchData(nWorkspaces, sessionsPerWS int) ([]protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now()
	workspaces := make([]protocol.Workspace, nWorkspaces)
	sessions := make([]protocol.SessionSnapshot, 0, nWorkspaces*sessionsPerWS)
	for i := range nWorkspaces {
		wsID := fmt.Sprintf("ws-%04d", i)
		workspaces[i] = protocol.Workspace{
			ID:        wsID,
			ProjectID: fmt.Sprintf("proj-%02d", i%10),
			Title:     fmt.Sprintf("Workspace %04d", i),
			Branch:    fmt.Sprintf("feat/ws-%04d", i),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
		for j := range sessionsPerWS {
			st := protocol.SessionStatusIdle
			var perms []protocol.SessionPermissionRequest
			if i%7 == 0 && j == 0 {
				st = protocol.SessionStatusRunning
			} else if i%11 == 0 && j == 0 {
				perms = []protocol.SessionPermissionRequest{{ID: fmt.Sprintf("perm-%d", i)}}
			}
			sessions = append(sessions, protocol.SessionSnapshot{
				ID:                 fmt.Sprintf("se-%04d-%d", i, j),
				WorkspaceID:        wsID,
				Provider:           "claude",
				Status:             st,
				PendingPermissions: perms,
				LastSequence:       int64(j + 1),
				UpdatedAt:          now.Add(-time.Duration(i+j) * time.Second),
			})
		}
	}
	return workspaces, sessions
}

// BenchmarkFleetLanesUpdate400 measures FleetScreen reactive updates (sorting + KPIs + rows) for 400 workspaces & 1,200 sessions.
func BenchmarkFleetLanesUpdate400(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(400, 3)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavFleet)
		s.FleetViewMode.Set("lanes")
		return screens.FleetScreen(cx, s)
	}, nsgotest.Size(1280, 900), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkFleetKanbanUpdate400 measures FleetScreen Kanban mode reactive updates for 400 workspaces & 1,200 sessions.
func BenchmarkFleetKanbanUpdate400(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(400, 3)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavFleet)
		s.FleetViewMode.Set("kanban")
		return screens.FleetScreen(cx, s)
	}, nsgotest.Size(1280, 900), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkHomeViewUpdate300 measures HomeScreen reactive updates when sessions update across 300 workspaces.
func BenchmarkHomeViewUpdate300(b *testing.B) {
	workspaces, sessions := seedFleetBenchData(300, 3)
	projects := make([]protocol.Project, 10)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%02d", i), Name: fmt.Sprintf("Project %02d", i), Path: fmt.Sprintf("/repo/proj-%02d", i)}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.ActiveNav.Set(state.NavHome)
		return HomeScreen(cx, s, false)
	}, nsgotest.Size(1280, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(50 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

func TestFleetSessionStatsAndBoardStatus(t *testing.T) {
	workspaces, sessions := seedFleetBenchData(40, 3)
	workspaces[5].BoardStatus = protocol.BoardDone
	workspaces[6].CheckoutStatus = &protocol.CheckoutStatus{Dirty: true}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	stats := screens.BuildFleetSessionStats(sessions)
	app.Post(func() {
		for _, w := range workspaces {
			got := screens.EffectiveBoardStatusWith(s, w, stats)
			want := s.EffectiveBoardStatus(w)
			if got != want {
				t.Errorf("ws %s: effectiveBoardStatusWith = %q, want %q", w.ID, got, want)
			}
		}
	})
	app.Settle()
}
