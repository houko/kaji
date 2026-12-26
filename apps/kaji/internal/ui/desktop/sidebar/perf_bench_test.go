//go:build !js

package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedSidebarBenchData(nWorkspaces, sessionsPerWS int) ([]protocol.Project, []protocol.Workspace, []protocol.SessionSnapshot) {
	now := time.Now()
	projects := make([]protocol.Project, 20)
	for i := range projects {
		projects[i] = protocol.Project{
			ID:   fmt.Sprintf("proj-%02d", i),
			Name: fmt.Sprintf("Project %02d", i),
			Path: fmt.Sprintf("/repo/proj-%02d", i),
		}
	}
	workspaces := make([]protocol.Workspace, nWorkspaces)
	sessions := make([]protocol.SessionSnapshot, 0, nWorkspaces*sessionsPerWS)
	for i := range nWorkspaces {
		wsID := fmt.Sprintf("ws-%04d", i)
		projID := projects[i%len(projects)].ID
		parentID := ""
		if i > 0 && i%10 == 0 {
			parentID = fmt.Sprintf("ws-%04d", i-1)
		}
		workspaces[i] = protocol.Workspace{
			ID:                wsID,
			ProjectID:         projID,
			ParentWorkspaceID: parentID,
			Title:             fmt.Sprintf("Workspace %04d feature branch", i),
			Branch:            fmt.Sprintf("feat/task-%04d", i),
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
			CheckoutStatus: &protocol.CheckoutStatus{
				Additions: i % 50,
				Deletions: i % 20,
			},
		}
		for j := range sessionsPerWS {
			st := protocol.SessionStatusIdle
			var turnStart *time.Time
			if i%5 == 0 && j == 0 {
				st = protocol.SessionStatusRunning
				t0 := now.Add(-2 * time.Minute)
				turnStart = &t0
			}
			sessions = append(sessions, protocol.SessionSnapshot{
				ID:            fmt.Sprintf("se-%04d-%d", i, j),
				WorkspaceID:   wsID,
				Title:         fmt.Sprintf("Session %d", j),
				Provider:      "claude",
				Status:        st,
				TurnStartedAt: turnStart,
				UpdatedAt:     now.Add(-time.Duration(i+j) * time.Second),
				LastSequence:  int64(j + 1),
			})
		}
	}
	return projects, workspaces, sessions
}

func startSidebarBench(b *testing.B, nWorkspaces, sessionsPerWS int) (*nsgotest.App, *state.AppState, []protocol.SessionSnapshot) {
	b.Helper()
	projects, workspaces, sessions := seedSidebarBenchData(nWorkspaces, sessionsPerWS)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Sessions.Set(sessions)
		s.SelectedWorkspaceID.Set(workspaces[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(320, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s, sessions
}

// BenchmarkSidebarSessionsUpdate300 measures reactive update cost of a mounted 300-workspace / 900-session sidebar when sessions update.
func BenchmarkSidebarSessionsUpdate300(b *testing.B) {
	app, s, sessions := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.SessionSnapshot, len(sessions))
		copy(next, sessions)
		next[0].LastSequence = int64(100 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Sessions.Set(next) })
		app.Settle()
	}
}

// BenchmarkSidebarSelectSwitch300 measures reactive update cost of switching SelectedWorkspaceID in a 300-workspace sidebar.
func BenchmarkSidebarSelectSwitch300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		id := fmt.Sprintf("ws-%04d", i%300)
		app.Post(func() { s.SelectedWorkspaceID.Set(id) })
		app.Settle()
	}
}

// BenchmarkSidebarRowStates300 measures toggling picked selection, keyboard cursor, and snooze menu across 300 mounted sidebar rows.
func BenchmarkSidebarRowStates300(b *testing.B) {
	app, s, _ := startSidebarBench(b, 300, 3)
	pickedSets := make([][]string, 10)
	for k := range pickedSets {
		set := make([]string, 20)
		for j := range set {
			set[j] = fmt.Sprintf("ws-%04d", (k*17+j)%300)
		}
		pickedSets[k] = set
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cur := fmt.Sprintf("ws-%04d", i%300)
		picked := pickedSets[i%len(pickedSets)]
		app.Post(func() {
			s.Shell.SidebarCursor.Set(cur)
			s.Shell.SelectedWorkspaceIDs.Set(picked)
		})
		app.Settle()
	}
}
