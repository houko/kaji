package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMergeWorkspaceSnapshotKeepsLaterWrites(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.upsertWorkspace(protocol.Workspace{ID: "old", Title: "before"})
	since := s.workspaceWrites.count.Load()

	// After the snapshot was read: a workspace is created and an existing one renamed.
	s.upsertWorkspace(protocol.Workspace{ID: "demo", Title: "demo"})
	s.upsertWorkspace(protocol.Workspace{ID: "old", Title: "renamed"})

	got := s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "old", Title: "before"}, {ID: "other", Title: "other"}}, since)
	want := []protocol.Workspace{{ID: "demo", Title: "demo"}, {ID: "old", Title: "renamed"}, {ID: "other", Title: "other"}}
	if len(got) != len(want) {
		t.Fatalf("merged %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Title != want[i].Title {
			t.Fatalf("merged %+v, want %+v", got, want)
		}
	}

	// A snapshot read after every write replaces the list as it is.
	fresh := []protocol.Workspace{{ID: "demo", Title: "demo"}}
	if got := s.mergeWorkspaceSnapshot(fresh, s.workspaceWrites.count.Load()); len(got) != 1 || got[0].ID != "demo" {
		t.Fatalf("fresh snapshot merged into %+v", got)
	}
}

func TestMergeAgentSnapshotKeepsAgentsCreatedAfterTheRead(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Agents: core.NewSignalFunc(cx, []protocol.AgentSnapshot(nil), nil)}
	s.upsertAgent(protocol.AgentSnapshot{ID: "impl"})
	since := s.agentWrites.count.Load()

	// After the list was read, another agent is created in the workspace.
	s.upsertAgent(protocol.AgentSnapshot{ID: "review"})

	got := s.mergeAgentSnapshot([]protocol.AgentSnapshot{{ID: "impl"}, {ID: "other"}}, since)
	if len(got) != 3 || got[0].ID != "review" || got[1].ID != "impl" || got[2].ID != "other" {
		t.Fatalf("merged %+v, want review, impl, other", got)
	}

	// A list read after every write replaces the list as it is: an agent it lacks was deleted.
	if got := s.mergeAgentSnapshot([]protocol.AgentSnapshot{{ID: "impl"}}, s.agentWrites.count.Load()); len(got) != 1 || got[0].ID != "impl" {
		t.Fatalf("fresh list merged into %+v", got)
	}
}
