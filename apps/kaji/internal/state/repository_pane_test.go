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

func TestSessionsWorkingInCheckout(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot{
		{ID: "1", Title: "Builder", WorkspaceID: "ws", Cwd: `C:\src\app`, Status: protocol.SessionStatusRunning},
		{ID: "2", Title: "Idle", WorkspaceID: "ws", Status: protocol.SessionStatusIdle},
		{ID: "3", Title: "Neighbour", WorkspaceID: "third", Cwd: "C:/src/app/", Status: protocol.SessionStatusInitializing},
		{ID: "4", Title: "Fixer", WorkspaceID: "other", Cwd: `C:\src\fix`, Status: protocol.SessionStatusRunning},
		{ID: "5", Title: "Gone", WorkspaceID: "ws", Archived: true, Status: protocol.SessionStatusRunning},
	}, nil)}
	trees := []string{"C:/src/app", "C:/src/fix"}
	if got := s.SessionsWorkingIn("ws", []string{"C:/src/app"}, trees); !slices.Equal(got, []string{"Builder", "Neighbour"}) {
		t.Fatalf("in the workspace: %v", got)
	}
	if got := s.SessionsWorkingIn("", []string{"C:/src/fix"}, trees); !slices.Equal(got, []string{"Fixer"}) {
		t.Fatalf("in another worktree: %v", got)
	}
	// A session below the checkout's top works in it, unless a worktree kept there is what it works in.
	trees = []string{"/src/app", "/src/app/.trees/fix"}
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "1", Title: "Web", WorkspaceID: "web", Cwd: "/src/app/apps/web", Status: protocol.SessionStatusRunning},
		{ID: "2", Title: "Tree", WorkspaceID: "tree", Cwd: "/src/app/.trees/fix/apps", Status: protocol.SessionStatusRunning},
		{ID: "3", Title: "Lookalike", WorkspaceID: "x", Cwd: "/src/app2", Status: protocol.SessionStatusRunning},
	})
	if got := s.SessionsWorkingIn("ws", []string{"/src/app"}, trees); !slices.Equal(got, []string{"Web"}) {
		t.Fatalf("below the checkout: %v", got)
	}
	if got := s.SessionsWorkingIn("", []string{"/src/app/.trees/fix"}, trees); !slices.Equal(got, []string{"Tree"}) {
		t.Fatalf("in the worktree inside it: %v", got)
	}
	if got := s.SessionsWorkingIn("", []string{"C:/src/none"}, trees); len(got) != 0 {
		t.Fatalf("in an unused worktree: %v", got)
	}
	// A session's own subagents can go on after its turn.
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "1", Title: "Delegator", WorkspaceID: "ws", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{Status: protocol.ProviderSubagentRunning}}},
		{ID: "2", Title: "Dismissed", WorkspaceID: "ws", Status: protocol.SessionStatusIdle, ProviderSubagents: []protocol.ProviderSubagent{{Status: protocol.ProviderSubagentRunning, Dismissed: true}}},
	})
	if got := s.SessionsWorkingIn("ws", nil, nil); !slices.Equal(got, []string{"Delegator"}) {
		t.Fatalf("with subagents: %v", got)
	}
}
