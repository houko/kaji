//go:build !js

package modals

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSheets mounts the sheets about workspaces and sessions on a phone that shows the computer at url.
func startSheets(t *testing.T, url string, size core.Size, scale float32) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneSheets.Provide(cx, PhoneSheets())
		cx.SetTheme(theme.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		st.CompactLayout.Set(true)
		return core.View{Style: phone.Fill, Children: []core.Node{
			workspaceRenameDialog(cx, st), labelManagerDialog(cx, st), snoozeCustomDialog(cx, st), archiveConfirmDialog(cx, st), bulkArchiveDialog(cx, st), dirtyCloseDialog(cx, st), resourceEndDialog(cx, st), titleRegenerateDialog(cx, st), sessionMoveDialog(cx, st), workspaceMirrorDialog(cx, st),
		}}
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", FontScale: scale}))
	return app, st
}

// TestWorkspaceSheetsOnPhone renames a workspace, keeps its labels in order, snoozes it and archives it, each from the sheet a menu opens.
func TestWorkspaceSheetsOnPhone(t *testing.T) {
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "workspace-sheets-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "refresh"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Workspace.ID
	app, st := startSheets(t, d.WSURL(), core.Size{Width: 390, Height: 844}, 1)
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Workspaces.GetUntracked()) == 1
	})
	saved := func() protocol.Workspace {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		return list[slices.IndexFunc(list, func(w protocol.Workspace) bool { return w.ID == id })]
	}

	app.Post(func() { st.RenameWorkspaceID.Set(id) })
	app.WaitFor("id:workspace-rename-save", 3*time.Second)
	if got := app.Find("id:workspace-rename-input").Text; got != "refresh" {
		t.Fatalf("the name to change is %q", got)
	}
	if app.Exists("text:Cancel") || app.Exists("id:workspace-details-origin") {
		t.Error("the sheet holds more than the name, the status and Save")
	}
	app.Clear("id:workspace-rename-input")
	if !app.Find("id:workspace-rename-save").Props.Disabled {
		t.Error("a workspace can be saved without a name")
	}
	app.Type("id:workspace-rename-input", "Refresh tokens")
	app.Type("id:workspace-comment-input", "Waiting on review")
	app.Press("id:workspace-rename-save")
	app.WaitForGone("id:workspace-rename-dialog", 5*time.Second)
	if w := saved(); w.Title != "Refresh tokens" || w.Comment != "Waiting on review" {
		t.Fatalf("saved %q with the status %q", w.Title, w.Comment)
	}

	app.Post(func() { st.LabelManagerOpen.Set(true) })
	app.WaitFor("id:label-manager-dialog", 3*time.Second)
	app.Type("id:label-name-input", "backend")
	app.Press("id:label-color-red")
	app.Press("id:label-create-btn")
	app.WaitFor("id:label-row-backend", 5*time.Second)
	app.Press("id:label-row-backend")
	app.WaitFor("id:label-edit-save", 3*time.Second)
	app.Clear("id:label-edit-name")
	app.Type("id:label-edit-name", "server")
	app.Press("id:label-edit-save")
	app.WaitForGone("id:label-edit-sheet", 3*time.Second)
	app.WaitFor("id:label-manager-dialog >> text:server", 5*time.Second)
	if labels, err := cl.ListLabels(ctx); err != nil || len(labels) != 1 || labels[0].Name != "server" || labels[0].Color != "red" {
		t.Fatalf("labels = %+v, %v", labels, err)
	}
	app.Press("id:label-row-backend")
	app.WaitFor("id:label-edit-delete", 3*time.Second)
	app.Press("id:label-edit-delete")
	app.WaitUntil(5*time.Second, func() bool { return len(st.Labels.GetUntracked()) == 0 })
	app.Post(func() { st.LabelManagerOpen.Set(false) })
	app.WaitForGone("id:label-manager-dialog", 3*time.Second)

	app.Post(func() { st.Shell.SnoozeCustomWS.Set(id) })
	app.WaitFor("id:snooze-custom-save", 3*time.Second)
	app.Press("id:snooze-custom-save")
	app.WaitForGone("id:snooze-custom-dialog", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { w := saved(); return w.IsSnoozed(time.Now()) })

	app.Post(func() { w := saved(); st.ArchiveConfirmWS.Set(&w) })
	app.WaitFor("id:archive-confirm-delete", 3*time.Second)
	if app.Exists("id:archive-confirm-keep") {
		t.Error("archiving a folder offers to delete a worktree it does not have")
	}
	app.Press("id:archive-confirm-delete")
	app.WaitForGone("id:archive-confirm-dialog", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return saved().Archived })
}

// TestWorkspaceSheetsFitSmallPhone opens every sheet on the narrowest phone in large text: what a finger presses is large enough and inside the screen, and a sheet has one main action at most.
func TestWorkspaceSheetsFitSmallPhone(t *testing.T) {
	const width = 320
	app, st := startSheets(t, "ws://127.0.0.1:1", core.Size{Width: width, Height: 640}, 1.3)
	worktree := protocol.Workspace{ID: "w", Title: "Refresh the tokens of every session that is still open", Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Dirty: true, Ahead: 2}}
	host := protocol.ConnectedHost{ID: "h", Name: "Workstation in the office", Status: "online"}
	move := protocol.SessionMoveSnapshot{ID: "m", SessionID: "a", HostName: host.Name}
	sending, done := move, move
	sending.Phase, sending.TotalBytes, sending.SentBytes = protocol.SessionMoveSending, 1<<20, 1<<19
	done.Phase, done.Result = protocol.SessionMoveDone, &protocol.SessionImportResult{ServerID: "s", SessionID: "b", Branch: "feat/refresh"}
	mv := st.SessionMove
	for _, tc := range []struct {
		name, dialog string
		open, shut   func()
		pressed      []string
	}{
		{"rename", "workspace-rename-dialog", func() { st.Workspaces.Set([]protocol.Workspace{worktree}); st.RenameWorkspaceID.Set("w") }, func() { st.RenameWorkspaceID.Set("") }, []string{"workspace-rename-input", "workspace-comment-input", "workspace-rename-save"}},
		{"labels", "label-manager-dialog", func() {
			st.Labels.Set([]protocol.WorkspaceLabel{{ID: "l", Name: "backend", Color: "red"}, {ID: "k", Name: "customer", Color: "sky"}})
			st.LabelManagerOpen.Set(true)
		}, func() { st.LabelManagerOpen.Set(false) }, []string{"label-row-backend", "label-row-customer", "label-name-input", "label-color-violet", "label-color-blue", "label-create-btn"}},
		{"snooze", "snooze-custom-dialog", func() { st.Shell.SnoozeCustomWS.Set("w") }, func() { st.Shell.SnoozeCustomWS.Set("") }, []string{"snooze-custom-time", "snooze-custom-save"}},
		{"archive", "archive-confirm-dialog", func() { st.ArchiveConfirmWS.Set(&worktree) }, func() { st.ArchiveConfirmWS.Set(nil) }, []string{"archive-confirm-keep", "archive-confirm-delete"}},
		{"bulk", "bulk-archive-dialog", func() {
			st.Shell.BulkArchiveRisks.Set([]state.ArchiveRisk{state.WorkspaceArchiveRisk(worktree), {Workspace: protocol.Workspace{ID: "x", Title: "Nothing to lose"}}})
		}, func() { st.Shell.BulkArchiveRisks.Set(nil) }, []string{"bulk-archive-confirm"}},
		{"dirty", "dirty-close-dialog", func() {
			st.Shell.DirtyClose.Set(&state.DirtyCloseRequest{Dirty: []string{"/work/main.go", "/work/session/refresh.go"}})
		}, func() { st.Shell.DirtyClose.Set(nil) }, []string{"dirty-close-discard"}},
		{"end", "resource-end-dialog", func() {
			st.Resources.EndTarget.Set(&protocol.ResourceUsage{ID: "r", Name: "Refresh the tokens", Kind: protocol.ResourceKindSession})
		}, func() { st.Resources.EndTarget.Set(nil) }, []string{"resource-end-confirm"}},
		{"title", "title-regenerate-dialog", func() { st.Titles.Pending.Set(&state.TitleRegeneration{WorkspaceID: "w", Title: worktree.Title}) }, func() { st.Titles.Pending.Set(nil) }, []string{"title-regenerate-confirm"}},
		{"move", "session-move-dialog", func() {
			st.HubHosts.Set([]protocol.ConnectedHost{host, {ID: "o", Name: "Laptop", Status: "offline"}})
			mv.HostID.Set("h")
			mv.SessionID.Set("a")
			mv.Estimate.Set(&protocol.SessionMoveEstimate{SessionID: "a", HostID: "h", Files: 3, Bytes: 2048, Commits: 1, Branch: "feat/refresh", Blockers: []protocol.SessionMoveBlocker{{Code: protocol.SessionMoveBlockProjectMissing}}})
		}, mv.Close, []string{"session-move-host-h", "session-move-host-o", "session-move-mode-copy", "session-move-add-project", "session-move-start"}},
		{"moving", "session-move-dialog", func() { mv.SessionID.Set("a"); mv.Move.Set(&sending) }, mv.Close, []string{"session-move-cancel"}},
		{"moved", "session-move-dialog", func() { mv.SessionID.Set("a"); mv.Move.Set(&done) }, mv.Close, []string{"session-move-open"}},
		{"mirror", "workspace-mirror-dialog", func() {
			st.Mirror.Source.Set(&state.MirrorSource{ServerID: "s", HostName: host.Name, Workspace: worktree})
			st.Mirror.Target.Set("/work/kaji")
			st.Mirror.Plan.Set(&protocol.MirrorSnapshot{MirrorBranch: "mirror/refresh"})
		}, st.Mirror.Close, []string{"workspace-mirror-target", "workspace-mirror-mode-once", "workspace-mirror-start"}},
	} {
		// Not a subtest: it would run on another goroutine than the one the app's state belongs to.
		app.Post(tc.open)
		app.WaitFor("id:"+tc.dialog, 3*time.Second)
		app.Settle()
		app.Screenshot("workspace-sheet-" + tc.name)
		for _, id := range tc.pressed {
			f := app.Find("id:" + id).WindowFrame()
			if f.Size.Width < 43.5 || f.Size.Height < 43.5 || f.Origin.X < -.5 || f.Origin.X+f.Size.Width > width+.5 {
				t.Errorf("%s: %s is at %+v", tc.name, id, f)
			}
		}
		if app.Exists("text:/^(Cancel|Close)$/") {
			t.Errorf("%s: the sheet has a button that only closes it", tc.name)
		}
		app.Post(tc.shut)
		app.WaitForGone("id:"+tc.dialog, 3*time.Second)
	}
	app.Post(func() {
		mv.Move.Set(nil)
		mv.SessionID.Set("a")
		mv.HostID.Set("h")
		mv.Estimate.Set(&protocol.SessionMoveEstimate{SessionID: "a", HostID: "h", Blockers: []protocol.SessionMoveBlocker{{Code: protocol.SessionMoveBlockProjectMissing}}})
	})
	app.WaitFor("id:session-move-add-project", 3*time.Second)
	app.Press("id:session-move-add-project")
	if !mv.AddProject.GetUntracked() || !core.Untracked(st.Scope, mv.CanStart) {
		t.Error("pressing the row does not clone the repository on the other computer")
	}
	app.Press("id:session-move-mode-copy")
	app.WaitFor("id:session-move-start >> text:Copy to "+host.Name, 3*time.Second)
}
