package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestHomeProjectChoices(t *testing.T) {
	disk := mapBackend{}
	projects := []protocol.Project{
		{ID: "a", Name: "Docs", Path: "/alpha/docs", IsGitRepo: true, DefaultBranch: "main"},
		{ID: "b", Name: "Docs", Path: "/beta/docs", IsGitRepo: true, DefaultBranch: "trunk"},
	}
	h := dispatchHome(t, disk)
	h.app.Projects.Set(projects)
	h.SetProject("b")
	h.SetDraft("publish")
	h.SetBaseBranch("release/next")
	h.ToggleProjectPin(projects[1])
	h.SetProject("a")
	h = dispatchHome(t, disk)
	h.app.Projects.Set(projects)
	h.app.Workspaces.Set([]protocol.Workspace{
		{ProjectID: "b", Cwd: projects[1].Path, CheckoutStatus: &protocol.CheckoutStatus{Additions: 12}},
		{ProjectID: "b", Kind: protocol.WorkspaceKindWorktree, Cwd: "/lane", UpdatedAt: time.Unix(1, 0), CheckoutStatus: &protocol.CheckoutStatus{Additions: 99}},
		{ProjectID: "a", UpdatedAt: time.Unix(2, 0)},
		{ProjectID: "b", Archived: true, UpdatedAt: time.Unix(3, 0)},
	})
	if h.Project().ID != "a" {
		t.Fatal("selection without a draft did not survive restart")
	}
	if got := h.ProjectChoices(""); len(got) != 2 || got[0].Project.ID != "b" || !got[0].Pinned || !got[0].Draft || got[1].Draft || got[1].Pinned {
		t.Fatalf("project preferences after restart: %+v", got)
	}
	if got := h.ProjectChoices("NEXT  docs BETA"); len(got) != 1 || got[0].Checkout == nil || got[0].Checkout.Additions != 12 {
		t.Fatalf("search and checkout: %+v", got)
	}
	h.ToggleProjectPin(projects[1])
	if got := h.ProjectChoices(""); got[0].Project.ID != "a" {
		t.Fatal("unpin did not restore activity ordering")
	}
	h.ToggleProjectPin(projects[1])
	h.app.ActiveHostID.Set("remote")
	h.SetProject("b")
	if h.BaseBranch() != "trunk" || h.ProjectChoices("beta")[0].Pinned || h.Draft() != "" {
		t.Fatal("project preferences crossed hosts")
	}
	h.app.ActiveHostID.Set("local")
	h.SetProject("b")
	if h.BaseBranch() != "release/next" {
		t.Fatal("lost local branch")
	}
	h.app.Projects.Set([]protocol.Project{{ID: "b", Name: "Docs", Path: "/moved/docs", IsGitRepo: true, DefaultBranch: "stable"}})
	if h.BaseBranch() != "stable" || h.ProjectChoices("")[0].Pinned || h.Draft() != "" {
		t.Fatal("reused ID inherited another path's preferences")
	}
}

func TestHomeBranchRecovery(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	h.app.Projects.Set([]protocol.Project{{ID: "a", Path: "/a", IsGitRepo: true, DefaultBranch: "main"}})
	h.SetDraft("review")
	h.SetWorktree(true)
	h.SetBaseBranch("release")
	r, ok := h.takeDispatch()
	if !ok || r.BaseBranch != "release" {
		t.Fatal("missing worktree base")
	}
	h.SetBaseBranch("feature")
	if !h.RestoreDispatch(r.Key) || h.BaseBranch() != "release" {
		t.Fatal("recovery did not restore the original base")
	}
	replay, ok := h.takeDispatch()
	if !ok || replay.Key != r.Key || !h.RestoreDispatch(replay.Key) {
		t.Fatal("unchanged branch lost receipt")
	}
	h.SetBaseBranch("")
	changed, ok := h.takeDispatch()
	if !ok || changed.Key == r.Key || changed.BaseBranch != "main" {
		t.Fatal("changed branch reused the old request")
	}
	h.SetWorktree(false)
	h.SetBaseBranch("feature")
	h.SetDraft("direct")
	if direct, ok := h.takeDispatch(); !ok || direct.BaseBranch != "" {
		t.Fatal("direct task got a worktree base")
	}
	h.Count.Set(2)
	h.app.Workspaces.Set([]protocol.Workspace{{ID: "base", Cwd: "/a", BaseBranch: "trunk"}})
	h.SetDraft("compare")
	if arena, ok := h.takeDispatch(); !ok || arena.arena().BaseBranch != "feature" || arena.BaseWorkspaceID != "base" {
		t.Fatal("arena ignored selected branch")
	}
}

func TestHomeProjectOwnerOrder(t *testing.T) {
	disk := mapBackend{}
	projects := []protocol.Project{
		{ID: "a", Name: "Atlas", Path: "/atlas", RemoteURL: "git@example.org:frontend/atlas.git"},
		{ID: "b", Name: "Books", Path: "/books", RemoteURL: "https://example.org/backend/books.git"},
		{ID: "c", Name: "Code", Path: "/code"},
		{ID: "d", Name: "Docs", Path: "/docs", RemoteURL: "https://example.org/frontend/docs.git"},
	}
	h := dispatchHome(t, disk)
	h.app.Projects.Set(projects)
	h.ToggleOwnerGroups()
	h.ToggleProjectPin(projects[0])
	if g := h.ProjectGroups(""); len(g) != 4 || g[0].Key != "pinned" || g[1].Owner != "backend" || len(g[2].Items) != 1 || g[3].Owner != "" {
		t.Fatalf("grouping: %+v", g)
	}
	h.MoveOwner("frontend", -1)
	h = dispatchHome(t, disk)
	h.app.Projects.Set(projects)
	if g := h.ProjectGroups(""); len(g) != 4 || g[1].Owner != "frontend" {
		t.Fatal("owner order was not saved")
	}
	if g := h.ProjectGroups("FRONTEND"); len(g) != 2 || g[0].Key != "pinned" || g[1].Key != "all" || g[1].Items[0].Project.ID != "d" {
		t.Fatal("owner search did not include all matches")
	}
	h.app.ActiveHostID.Set("other")
	if h.GroupByOwner() || len(h.ProjectGroups("")) != 1 {
		t.Fatal("hosts shared their layouts")
	}
}

func TestHomeLegacyBranchReceipt(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	h.app.Projects.Set([]protocol.Project{{ID: "a", Path: "/a", IsGitRepo: true, DefaultBranch: "main"}})
	b := h.dispatches.GetUntracked().copy()
	b.Records = []HomeDispatch{{Key: "legacy", HostID: "local", ProjectID: "a", Path: "/a", Text: "review", Count: 1, Worktree: true}}
	if !h.save(b) || !h.RestoreDispatch("legacy") {
		t.Fatal("cannot restore previous version's receipt")
	}
	r, ok := h.takeDispatch()
	if !ok || r.Key != "legacy" || r.BaseBranch != "" {
		t.Fatal("replaying an implicit base changed the request")
	}
	if !h.RestoreDispatch("legacy") {
		t.Fatal("cannot restore a second time")
	}
	h.SetBaseBranch("release")
	r, ok = h.takeDispatch()
	if !ok || r.Key == "legacy" || r.BaseBranch != "release" {
		t.Fatal("explicit base reused the legacy request")
	}
}
