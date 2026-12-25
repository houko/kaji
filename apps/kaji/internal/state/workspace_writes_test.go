package state

import (
	"testing"
	"time"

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

func TestMergeSessionSnapshotKeepsSessionsCreatedAfterTheRead(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil)}
	s.upsertSession(protocol.SessionSnapshot{ID: "impl"})
	since := s.sessionWrites.count.Load()

	// After the list was read, another session is created in the workspace.
	s.upsertSession(protocol.SessionSnapshot{ID: "review"})

	got := s.mergeSessionSnapshot([]protocol.SessionSnapshot{{ID: "impl"}, {ID: "other"}}, since)
	if len(got) != 3 || got[0].ID != "review" || got[1].ID != "impl" || got[2].ID != "other" {
		t.Fatalf("merged %+v, want review, impl, other", got)
	}

	// A list read after every write replaces the list as it is: a session it lacks was deleted.
	if got := s.mergeSessionSnapshot([]protocol.SessionSnapshot{{ID: "impl"}}, s.sessionWrites.count.Load()); len(got) != 1 || got[0].ID != "impl" {
		t.Fatalf("fresh list merged into %+v", got)
	}
}

// A status the daemon pushes reaches every workspace in its folder, open or not: the sidebar counts and the question before an archive read it there.
func TestPushedStatusReachesTheWorkspaceRow(t *testing.T) {
	read := time.Now()
	clean := protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "develop", UpdatedAt: read}
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "a", Cwd: "/w/a", Kind: protocol.WorkspaceKindWorktree, BaseBranch: "develop", CheckoutStatus: &clean},
		{ID: "b", Cwd: "/w/b", Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Cwd: "/w/b", UpdatedAt: read}},
	})
	s.noteCheckoutStatus("/w/a/", protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "main", Dirty: true, Additions: 2, UpdatedAt: read.Add(time.Second)})
	a := s.workspaceByID("a")
	if st := a.CheckoutStatus; !st.Dirty || st.Additions != 2 || st.BaseBranch != "develop" {
		t.Errorf("the row has %+v", *st)
	}
	if !WorkspaceArchiveRisk(*a).Risky() {
		t.Error("archiving it would not ask")
	}
	if s.workspaceByID("b").CheckoutStatus.Dirty {
		t.Error("another folder's workspace took the status")
	}
	s.noteCheckoutStatus("/w/a", clean)
	if !s.workspaceByID("a").CheckoutStatus.Dirty {
		t.Error("an older reading replaced a newer one")
	}
}
