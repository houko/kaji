//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExplorerMoveFiles covers moving files within a workspace: a row let go on a folder of this computer or of another one, cut and paste, the way back, a name that is taken, a folder into itself, and an open file, which keeps what was typed in it.
func ExplorerMoveFiles(t *testing.T) {
	local, remote := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, local)
	fixture.SetUpCompany(t, remote)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	add := func(d *server.Daemon, title string) (string, string) {
		t.Helper()
		// A short neutral path keeps the machine's temp directory out of screenshots.
		root, err := os.MkdirTemp("/tmp", title+"-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		for _, rel := range []string{"README.md", "notes.txt", "docs/guide.md", "src/api/handler.go", "src/main.go", "src/README.md"} {
			writeTreeFile(t, root, rel, rel+"\n")
		}
		ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return root, ws.Workspace.ID
	}
	here, hereID := add(local, "storefront")
	there, thereID := add(remote, "billing-api")
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	open := func(id string) {
		t.Helper()
		app.WaitFor("id:ws-row-"+id, 10*time.Second)
		app.Press("id:ws-row-" + id)
		app.WaitFor("id:explorer-file-notes.txt", 10*time.Second)
	}
	// at waits until the file made as was lies at rel, with what it held, and no longer where it was.
	at := func(root, rel, was string) {
		t.Helper()
		app.WaitUntil(10*time.Second, func() bool {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			return err == nil && string(data) == was+"\n"
		})
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(was))); rel != was && err == nil {
			t.Fatalf("%s is still there", was)
		}
	}

	// 1. This computer: cut and paste, with the file open and not saved. Undo brings it back.
	open(hereID)
	app.Press("id:explorer-file-notes.txt")
	app.WaitFor("id:editor-tab-notes.txt", 5*time.Second)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.OpenFileContent.GetUntracked() == "notes.txt\n" })
	app.Post(func() { st.UpdateOpenFileContent("not saved yet") })
	app.Press("id:explorer-menu-notes.txt")
	app.WaitFor("id:explorer-cut-notes.txt", 3*time.Second)
	app.Press("id:explorer-cut-notes.txt")
	app.WaitFor("id:explorer-cut >> text:notes.txt", 3*time.Second)
	if app.Exists("id:explorer-cut-top") {
		t.Fatal("a file at the top is offered the top level")
	}
	app.Settle()
	app.Screenshot("explorer-move/after-cut")
	app.Press("id:explorer-menu-docs")
	app.WaitFor("id:explorer-paste-docs", 3*time.Second)
	app.Press("id:explorer-paste-docs")
	at(here, "docs/notes.txt", "notes.txt")
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.OpenFilePath.GetUntracked() == "docs/notes.txt" })
	got := fixture.ReadState(app, st.OpenFileContent.GetUntracked)
	if tabs := fixture.ReadState(app, func() int { return len(st.OpenFiles.GetUntracked()) }); got != "not saved yet" || tabs != 1 {
		t.Fatalf("the open file holds %q in %d tabs", got, tabs)
	}
	app.WaitForGone("id:explorer-cut", 3*time.Second)
	app.WaitFor("text:notes.txt → docs", 5*time.Second)
	app.WaitFor("id:explorer-file-guide.md", 5*time.Second)
	app.Settle()
	app.Screenshot("explorer-move/after")
	app.Press("text:Undo")
	at(here, "notes.txt", "notes.txt")
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.OpenFilePath.GetUntracked() == "notes.txt" })
	fixture.ExpireToasts(app)

	// 2. A row of this computer is a file for every app, and comes back as one.
	if fixture.Headless() {
		app.DropFiles("id:explorer-file-src", fileURL(here, "notes.txt"))
		at(here, "src/notes.txt", "notes.txt")
		fixture.WaitState(t, app, 5*time.Second, func() bool { return st.OpenFilePath.GetUntracked() == "src/notes.txt" })
		fixture.ExpireToasts(app)
	}

	// 3. Another computer: the row is dragged in the tree, a folder with what is in it, and not into itself.
	app.Post(func() { st.ConnectHost(state.HostEntry{ID: "studio", Name: "Build machine", URL: remote.WSURL()}) })
	open(thereID)
	app.DragTo("id:explorer-file-notes.txt", "id:explorer-file-docs")
	at(there, "docs/notes.txt", "notes.txt")
	fixture.ExpireToasts(app)
	app.DragTo("id:explorer-file-docs", "id:explorer-file-src")
	at(there, "src/docs/guide.md", "docs/guide.md")
	app.WaitFor("id:explorer-file-api", 5*time.Second)
	app.WaitFor("id:explorer-file-docs", 5*time.Second)
	fixture.ExpireToasts(app)
	app.DragTo("id:explorer-file-src", "id:explorer-file-api")
	app.Settle()
	at(there, "src/api/handler.go", "src/api/handler.go")

	// 4. A name that is taken stays where it is, and the reason is said.
	app.DragTo("id:explorer-file-README.md >> nth=1", "id:explorer-file-src")
	app.WaitFor("text:/already exists/", 5*time.Second)
	at(there, "README.md", "README.md")
	at(there, "src/README.md", "src/README.md")
	fixture.ExpireToasts(app)

	// 5. Cut and up to the top level.
	app.Press("id:explorer-menu-main.go")
	app.WaitFor("id:explorer-cut-main.go", 3*time.Second)
	app.Press("id:explorer-cut-main.go")
	app.WaitFor("id:explorer-cut-top", 3*time.Second)
	app.Press("id:explorer-cut-top")
	at(there, "main.go", "src/main.go")
	app.WaitForGone("id:explorer-cut", 3*time.Second)
}
