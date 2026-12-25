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

func seedSidebarBenchData(nWorkspaces, agentsPerWS int) ([]protocol.Project, []protocol.Workspace, []protocol.AgentSnapshot) {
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
	agents := make([]protocol.AgentSnapshot, 0, nWorkspaces*agentsPerWS)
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
		for j := range agentsPerWS {
			st := protocol.AgentStatusIdle
			var turnStart *time.Time
			if i%5 == 0 && j == 0 {
				st = protocol.AgentStatusRunning
				t0 := now.Add(-2 * time.Minute)
				turnStart = &t0
			}
			agents = append(agents, protocol.AgentSnapshot{
				ID:            fmt.Sprintf("ag-%04d-%d", i, j),
				WorkspaceID:   wsID,
				Title:         fmt.Sprintf("Agent %d", j),
				Provider:      "claude",
				Status:        st,
				TurnStartedAt: turnStart,
				UpdatedAt:     now.Add(-time.Duration(i+j) * time.Second),
				LastSequence:  int64(j + 1),
			})
		}
	}
	return projects, workspaces, agents
}

func startSidebarBench(b *testing.B, nWorkspaces, agentsPerWS int) (*nsgotest.App, *state.AppState, []protocol.AgentSnapshot) {
	b.Helper()
	projects, workspaces, agents := seedSidebarBenchData(nWorkspaces, agentsPerWS)
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		s.Agents.Set(agents)
		s.SelectedWorkspaceID.Set(workspaces[0].ID)
		s.ActiveNav.Set(state.NavWorkspace)
		return dragdrop.Area{Children: []core.Node{View{App: s}}}
	}, nsgotest.Size(320, 900), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s, agents
}

// BenchmarkSidebarAgentsUpdate300 measures reactive update cost of a mounted 300-workspace / 900-agent sidebar when agents update.
func BenchmarkSidebarAgentsUpdate300(b *testing.B) {
	app, s, agents := startSidebarBench(b, 300, 3)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.AgentSnapshot, len(agents))
		copy(next, agents)
		next[0].LastSequence = int64(100 + i)
		next[0].UpdatedAt = next[0].UpdatedAt.Add(time.Second)
		app.Post(func() { s.Agents.Set(next) })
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

// BenchmarkSidebarPhoneArchived1000 measures grouping and filtering 1,000 archived workspaces across 50 projects.
func BenchmarkSidebarPhoneArchived1000(b *testing.B) {
	now := time.Now()
	projects := make([]protocol.Project, 50)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("p-%02d", i), Name: fmt.Sprintf("Project %02d", i)}
	}
	workspaces := make([]protocol.Workspace, 1000)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%04d", i),
			ProjectID: projects[i%len(projects)].ID,
			Title:     fmt.Sprintf("Archived task %04d", i),
			Branch:    fmt.Sprintf("archive/branch-%04d", i),
			Comment:   "completed work",
			Archived:  true,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Workspaces.Set(workspaces)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var secs []state.SidebarSection
		app.Post(func() {
			secs = phoneArchived(s)
		})
		app.Settle()
		if len(secs) != 50 {
			b.Fatalf("got %d sections, want 50", len(secs))
		}
	}
}

func TestSidebarIndexHelpers(t *testing.T) {
	now := time.Now()
	agents := []protocol.AgentSnapshot{
		{ID: "child", WorkspaceID: "ws-1", ParentAgentID: "root", Title: "Child", UpdatedAt: now.Add(time.Minute)},
		{ID: "archived", WorkspaceID: "ws-1", Archived: true, Title: "Old", UpdatedAt: now.Add(2 * time.Minute)},
		{ID: "root-old", WorkspaceID: "ws-1", Title: "Root Old", UpdatedAt: now.Add(-time.Minute)},
		{ID: "root-new", WorkspaceID: "ws-1", Title: "Root New", UpdatedAt: now},
	}
	if id, title := rowAgentFrom(agents); id != "root-new" || title != "Root New" {
		t.Fatalf("rowAgentFrom = (%q, %q), want (root-new, Root New)", id, title)
	}
	if id, title := rowAgentFrom(nil); id != "" || title != "" {
		t.Fatalf("rowAgentFrom(nil) = (%q, %q), want empty", id, title)
	}

	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set([]protocol.Project{{ID: "p1", Name: "Alpha"}, {ID: "p2", Name: "Beta"}})
		s.Workspaces.Set([]protocol.Workspace{
			{ID: "w1", ProjectID: "p1", Title: "Fix bug", Branch: "fix/a", Archived: true, UpdatedAt: now},
			{ID: "w2", ProjectID: "p2", Title: "Add feat", Branch: "feat/b", Comment: "ready", Archived: true, UpdatedAt: now.Add(-time.Minute)},
			{ID: "w3", ProjectID: "p1", Title: "Active", Archived: false, UpdatedAt: now},
		})
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	var secs []state.SidebarSection
	app.Post(func() { secs = phoneArchived(s) })
	app.Settle()
	if len(secs) != 2 || secs[0].Name != "Alpha" || secs[1].Name != "Beta" {
		t.Fatalf("phoneArchived() = %+v", secs)
	}
	app.Post(func() {
		s.SidebarFilter.Set("feat/b ready")
		secs = phoneArchived(s)
	})
	app.Settle()
	if len(secs) != 1 || len(secs[0].Workspaces) != 1 || secs[0].Workspaces[0].ID != "w2" {
		t.Fatalf("phoneArchived(cross-field query) = %+v", secs)
	}
}
