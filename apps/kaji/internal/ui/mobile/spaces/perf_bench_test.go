//go:build !js

package spaces

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
	sessions := []protocol.SessionSnapshot{
		{ID: "child", WorkspaceID: "ws-1", ParentSessionID: "root", Title: "Child", UpdatedAt: now.Add(time.Minute)},
		{ID: "archived", WorkspaceID: "ws-1", Archived: true, Title: "Old", UpdatedAt: now.Add(2 * time.Minute)},
		{ID: "root-old", WorkspaceID: "ws-1", Title: "Root Old", UpdatedAt: now.Add(-time.Minute)},
		{ID: "root-new", WorkspaceID: "ws-1", Title: "Root New", UpdatedAt: now},
	}
	if id, title := sidebar.RowSessionFrom(sessions); id != "root-new" || title != "Root New" {
		t.Fatalf("rowSessionFrom = (%q, %q), want (root-new, Root New)", id, title)
	}
	if id, title := sidebar.RowSessionFrom(nil); id != "" || title != "" {
		t.Fatalf("rowSessionFrom(nil) = (%q, %q), want empty", id, title)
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
