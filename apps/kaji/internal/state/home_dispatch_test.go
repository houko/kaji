package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func dispatchHome(t *testing.T, disk mapBackend) *HomeState {
	t.Helper()
	s := newComposerTestState(disk)
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "a", Name: "Atlas", Path: "/a"}, {ID: "b", Name: "Books", Path: "/b"}}, nil)
	s.ActiveNav = core.NewSignal(s.Scope, NavHome)
	s.Home = newHomeState(s.Scope, s)
	return s.Home
}

func TestNewTaskWaitsForDirectory(t *testing.T) {
	for _, action := range []string{"existing", "empty", "navigate", "switch"} {
		t.Run(action, func(t *testing.T) {
			h := dispatchHome(t, mapBackend{})
			s := h.app
			s.NewWorkspaceOpen = core.NewSignal(s.Scope, false)
			s.Projects.Set(nil)
			h.Show(true)
			if s.NewWorkspaceOpen.GetUntracked() {
				t.Fatal("opened a dialog before the first directory arrived")
			}
			switch action {
			case "existing":
				s.Projects.Set([]protocol.Project{{ID: "first", Path: "/first"}})
			case "navigate":
				s.ActiveNav.Set(NavSettings)
			case "switch":
				s.ActiveHostID.Set("remote")
			}
			h.directoryLoaded()
			if s.NewWorkspaceOpen.GetUntracked() != (action == "empty") || h.FocusDispatch.GetUntracked() != (action == "existing") {
				t.Fatal("new task did not respect the loaded directory or newer navigation")
			}
		})
	}
}

func TestHomeUnassignedAndAttachmentRecovery(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	projects := h.app.Projects.GetUntracked()
	h.app.Projects.Set(nil)
	h.SetDraft("first")
	if _, ok := h.takeDispatch(); ok {
		t.Fatal("sent without a target")
	}
	h.app.Projects.Set(projects)
	h.SetProject("a")
	if h.Draft() != "first" {
		t.Fatal("lost unassigned draft")
	}
	att := protocol.SessionAttachment{Type: "uploaded_file", Name: "spec.md", Path: "/a/.kaji/uploads/one-spec.md"}
	h.addAttachment(homeKey("local", h.Project()), att)
	h.SetProject("b")
	h.SetDraft("other")
	if len(h.Attachments()) > 0 {
		t.Fatal("attachment leaked into B")
	}
	h = dispatchHome(t, disk)
	h.SetProject("a")
	if len(h.Attachments()) != 1 || h.Attachments()[0] != att {
		t.Fatal("lost attachment after restart")
	}
	r, ok := h.takeDispatch()
	if !ok || len(h.Attachments()) != 0 || len(r.Attachments) != 1 {
		t.Fatal("dispatch did not snapshot attachments")
	}
	if !h.RestoreDispatch(r.Key) {
		t.Fatal("could not restore")
	}
	next, ok := h.takeDispatch()
	if !ok || next.Key != r.Key || next.Attachments[0] != att {
		t.Fatal("recovery changed the dispatch identity")
	}
	h.SetProject("b")
	if h.Draft() != "other" {
		t.Fatal("lost B")
	}
}

func TestHomeDraftFollowsProjectAndHost(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	h.SetDraft("Atlas only")
	h.app.Workspaces.Set([]protocol.Workspace{{ProjectID: "b", UpdatedAt: time.Now()}})
	if h.Draft() != "Atlas only" || h.Project().ID != "a" {
		t.Fatal("recent activity took the composer away from its target")
	}
	h.SetProject("b")
	if h.Draft() != "" {
		t.Fatal("project B saw project A's draft")
	}
	h.SetDraft("Books only")
	h.app.ActiveHostID.Set("build")
	if h.Draft() != "" {
		t.Fatal("project IDs reused across hosts shared input")
	}
	h.SetProject("a")
	h.SetDraft("Remote Atlas")
	h = dispatchHome(t, disk)
	h.SetProject("a")
	if h.Draft() != "Atlas only" {
		t.Fatalf("lost A after relaunch: %q", h.Draft())
	}
	h.SetProject("b")
	if h.Draft() != "Books only" {
		t.Fatal("lost B after relaunch")
	}
	h.app.ActiveHostID.Set("build")
	h.SetProject("a")
	if h.Draft() != "Remote Atlas" {
		t.Fatal("lost remote A after relaunch")
	}
}

func TestHomeDispatchRecoveryNeverOverwrites(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	h.SetDraft("first")
	record, ok := h.takeDispatch()
	if !ok || record.Key == "" || h.Draft() != "" {
		t.Fatal("send must record before clearing")
	}
	h.SetDraft("second")
	h.SetProject("b")
	h = dispatchHome(t, disk)
	h.SetProject("b")
	if h.RestoreDispatch(record.Key) || h.Draft() != "" {
		t.Fatal("an occupied destination was overwritten or restored to B")
	}
	h.SetProject("a")
	if h.Draft() != "second" {
		t.Fatal("lost newer input")
	}
	h.SetDraft("")
	if !h.RestoreDispatch(record.Key) || h.Draft() != "first" {
		t.Fatal("could not recover interrupted dispatch at its original target")
	}
	if h.RestoreDispatch(record.Key) {
		t.Fatal("record was recovered twice")
	}
}

func TestDispatchInPlaceOnlyAfterACertainFailure(t *testing.T) {
	failed := protocol.CreationSnapshot{Phase: protocol.CreationFailed, FailedStage: protocol.CreationStageWorkspace, Revision: 1, Error: "hook failed"}
	unknown, session := failed, failed
	unknown.OutcomeUnknown = true
	session.FailedStage = protocol.CreationStageSession
	for name, tc := range map[string]struct {
		snap     protocol.CreationSnapshot
		worktree bool
		want     bool
	}{
		"worktree failed":     {failed, true, true},
		"outcome unknown":     {unknown, true, false},
		"session failed":      {session, true, false},
		"no worktree wanted":  {failed, false, false},
		"no answer came back": {protocol.CreationSnapshot{}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := dispatchHome(t, mapBackend{})
			h.SetWorktree(tc.worktree)
			h.SetDraft("first")
			r, ok := h.takeDispatch()
			if !ok {
				t.Fatal("missing record")
			}
			h.running.Set(map[string]bool{r.Key: true})
			tc.snap.IdempotencyKey = r.Key
			h.progress(tc.snap)
			h.running.Set(map[string]bool{})
			b, i := h.lookup(r.Key)
			if i < 0 || b.Records[i].NoWorktree() != tc.want {
				t.Fatalf("NoWorktree = %v, want %v", !tc.want, tc.want)
			}
			h.app.ActiveHostID.Set("elsewhere")
			if h.DispatchInPlace(r.Key) {
				t.Fatal("started on another host")
			}
			h.app.ActiveHostID.Set("local")
			if !tc.want && h.DispatchInPlace(r.Key) {
				t.Fatal("started a second time beside a task that may run")
			}
		})
	}
}

func TestDispatchChangedHostDoesNotRebind(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	h.SetDraft("first")
	r, ok := h.takeDispatch()
	if !ok {
		t.Fatal("missing record")
	}
	h.app.ActiveHostID.Set("elsewhere")
	if h.RestoreDispatch(r.Key) || h.RetryDispatch(r.Key) {
		t.Fatal("cross-host restore or resend")
	}
	h.app.ActiveHostID.Set("local")
	h.app.Projects.Set([]protocol.Project{{ID: "a", Name: "Other", Path: "/other"}})
	if h.RetryDispatch(r.Key) {
		t.Fatal("retargeted a pending dispatch")
	}
}

func TestArenaReceiptSurvivesReopenAndBindsSlots(t *testing.T) {
	storage := mapBackend{}
	h := dispatchHome(t, storage)
	req := protocol.ArenaLaunchRequest{BaseWorkspaceID: "base", Prompt: "inspect", Slots: []protocol.ArenaSlot{{Provider: "demo", Model: "a"}, {Provider: "demo", Model: "b"}}}
	saved, ok := h.app.reserveArena(req)
	if !ok || saved.IdempotencyKey == "" {
		t.Fatal("missing receipt")
	}
	h.running.Set(map[string]bool{saved.IdempotencyKey: true})
	if _, ok = h.app.reserveArena(req); ok {
		t.Fatal("double submit")
	}
	h = dispatchHome(t, storage)
	retry, ok := h.app.reserveArena(req)
	if !ok || retry.IdempotencyKey != saved.IdempotencyKey {
		t.Fatal("reopened arena lost its key")
	}
	h.app.ActiveHostID.Set("remote")
	if _, ok = h.app.PendingArena("base"); ok {
		t.Fatal("foreign receipt")
	}
	h.app.ActiveHostID.Set("local")
	req.Slots[1].Model = "new"
	changed, ok := h.app.reserveArena(req)
	if !ok || changed.IdempotencyKey == saved.IdempotencyKey {
		t.Fatal("retargeted previous key")
	}
}
