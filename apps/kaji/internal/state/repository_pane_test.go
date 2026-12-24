//go:build !js && !ios && !android

package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRepositoryPaneAvailability(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{
		Scope:               cx,
		CompactLayout:       core.NewSignal(cx, false),
		SelectedWorkspaceID: core.NewSignal(cx, "ws"),
		ActivePane:          core.NewSignal(cx, PaneChat),
		SplitPane:           core.NewSignal(cx, PaneKind("")),
		OpenToolPanes:       core.NewSignalFunc(cx, []PaneKind(nil), nil),
		ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{Features: protocol.ServerFeatures{GitHost: true}, Access: &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}}}),
		CheckoutStatus:      core.NewSignal(cx, &protocol.CheckoutStatus{IsGitRepo: true}),
	}
	if !s.RepositoryPaneAvailable() {
		t.Fatal("no repository view on a Git checkout")
	}
	if got := s.RepositoryPaneWorkspace(); got != "" {
		t.Fatalf("a view is kept for %q before its tab opens", got)
	}
	s.OpenToolPanes.Set([]PaneKind{PaneRepository})
	if got := s.RepositoryPaneWorkspace(); got != "ws" {
		t.Fatalf("kept view = %q while its tab is open", got)
	}
	full := s.ServerInfo.GetUntracked()
	for name, change := range map[string]func(){
		"an older daemon": func() { info := full; info.Features.GitHost = false; s.ServerInfo.Set(info) },
		"a viewer": func() {
			info := full
			info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead}}
			s.ServerInfo.Set(info)
		},
		"a plain folder":   func() { s.CheckoutStatus.Set(&protocol.CheckoutStatus{}) },
		"a compact window": func() { s.CompactLayout.Set(true) },
		"no workspace":     func() { s.SelectedWorkspaceID.Set("") },
	} {
		change()
		if s.RepositoryPaneAvailable() || s.RepositoryPaneWorkspace() != "" {
			t.Errorf("%s has a repository view", name)
		}
		s.ServerInfo.Set(full)
		s.CheckoutStatus.Set(&protocol.CheckoutStatus{IsGitRepo: true})
		s.CompactLayout.Set(false)
		s.SelectedWorkspaceID.Set("ws")
	}
}

func TestAgentsWorkingInCheckout(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace{{ID: "ws", Cwd: `C:\src\app`}, {ID: "other", Cwd: "C:/src/fix"}}, nil), Agents: core.NewSignalFunc(cx, []protocol.AgentSnapshot{
		{ID: "1", Title: "Builder", WorkspaceID: "ws", Cwd: `C:\src\app`, Status: protocol.AgentStatusRunning},
		{ID: "2", Title: "Idle", WorkspaceID: "ws", Status: protocol.AgentStatusIdle},
		{ID: "3", Title: "Neighbour", WorkspaceID: "third", Cwd: "C:/src/app/", Status: protocol.AgentStatusInitializing},
		{ID: "4", Title: "Fixer", WorkspaceID: "other", Cwd: `C:\src\fix`, Status: protocol.AgentStatusRunning},
		{ID: "5", Title: "Gone", WorkspaceID: "ws", Archived: true, Status: protocol.AgentStatusRunning},
	}, nil)}
	if got := s.AgentsWorkingIn("ws", "C:/src/app"); !slices.Equal(got, []string{"Builder", "Neighbour"}) {
		t.Fatalf("in the workspace: %v", got)
	}
	if got := s.AgentsWorkingIn("", "C:/src/fix"); !slices.Equal(got, []string{"Fixer"}) {
		t.Fatalf("in another worktree: %v", got)
	}
	if got := s.AgentsWorkingIn("", "C:/src/none"); len(got) != 0 {
		t.Fatalf("in an unused worktree: %v", got)
	}
}
