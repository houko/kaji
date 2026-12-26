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

// A list that RefreshAll read before the daemon pushed a change of a session must not undo it, also when the change added no row to the conversation.
func TestAnOlderSessionListDoesNotUndoAPush(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil)}
	read := protocol.SessionSnapshot{ID: "impl", Sequence: 7, LaterMessages: []protocol.LaterMessage{{ID: "one"}}}
	s.upsertSession(read)
	since := s.sessionWrites.count.Load()
	if s.sessionOutdated(read, s.Sessions.GetUntracked()[0], since) {
		t.Fatal("a list read after every write is outdated")
	}

	pushed := read
	pushed.LaterMessages = []protocol.LaterMessage{{ID: "one"}, {ID: "two"}}
	s.upsertSession(pushed)
	if !s.sessionOutdated(read, s.Sessions.GetUntracked()[0], since) {
		t.Fatal("the older list takes the second message away")
	}

	// A record with more of the conversation is newer whatever was written.
	further := read
	further.Sequence = 8
	if s.sessionOutdated(further, s.Sessions.GetUntracked()[0], since) {
		t.Fatal("a later record is outdated")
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

// A status pushed while the list was read is newer than the one in the list, but says nothing about the rest of the record, nor that the workspace still exists.
func TestMergeWorkspaceSnapshotTakesOnlyTheStatusOfAPush(t *testing.T) {
	read := time.Now()
	status := func(after time.Duration, dirty bool) *protocol.CheckoutStatus {
		return &protocol.CheckoutStatus{Cwd: "/w/a", IsGitRepo: true, BaseBranch: "main", Dirty: dirty, UpdatedAt: read.Add(after)}
	}
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace(nil), nil)}
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "a", Title: "old", Cwd: "/w/a", CheckoutStatus: status(0, false)},
		{ID: "other-host", Cwd: "/w/a", CheckoutStatus: status(0, false)},
	})
	since := s.workspaceWrites.count.Load()
	s.noteCheckoutStatus("/w/a", *status(2*time.Second, true))

	got := s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Title: "new", Archived: true, Cwd: "/w/a", BaseBranch: "develop", CheckoutStatus: status(time.Second, false)}}, since)
	if len(got) != 1 {
		t.Fatalf("merged %+v, want the one workspace of the list", got)
	}
	if a := got[0]; a.Title != "new" || !a.Archived || !a.CheckoutStatus.Dirty || a.CheckoutStatus.BaseBranch != "develop" {
		t.Errorf("merged %+v with status %+v", a, *a.CheckoutStatus)
	}

	// A status read after the push wins over it.
	got = s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Cwd: "/w/a", CheckoutStatus: status(3*time.Second, false)}}, since)
	if got[0].CheckoutStatus.Dirty {
		t.Error("an older push replaced the status of the list")
	}

	// A record the daemon sends after a rename carries the status it once stored.
	s.upsertWorkspace(protocol.Workspace{ID: "a", Title: "renamed", Cwd: "/w/a", BaseBranch: "develop", CheckoutStatus: status(0, false)})
	if a := s.workspaceByID("a"); a.Title != "renamed" || !a.CheckoutStatus.Dirty || a.CheckoutStatus.BaseBranch != "develop" {
		t.Errorf("after a rename the row is %+v with status %+v", *a, *a.CheckoutStatus)
	}
	got = s.mergeWorkspaceSnapshot([]protocol.Workspace{{ID: "a", Title: "new", Cwd: "/w/a", CheckoutStatus: status(3*time.Second, false)}}, since)
	if len(got) != 1 || got[0].Title != "renamed" || got[0].CheckoutStatus.Dirty {
		t.Errorf("a rename during the read merged into %+v with status %+v", got[0], *got[0].CheckoutStatus)
	}
}
