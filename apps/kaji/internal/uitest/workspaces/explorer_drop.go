//go:build !js

package workspaces

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExplorerDropFiles covers files from this computer in the file tree: a drop on a folder and on a file goes where it was let go, one on the panel to the workspace, nothing there is replaced, a folder arrives with what is in it, what is dragged out carries its path, and what does not arrive stays on screen with its reason until it is tried again.
func ExplorerDropFiles(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	folder := func(name string) string {
		t.Helper()
		// A short neutral path keeps the machine's temp directory out of screenshots.
		dir, err := os.MkdirTemp("/tmp", name+"-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		return dir
	}
	root, desk := folder("storefront"), folder("desk")
	for _, rel := range []string{"README.md", "package.json", "docs/notes.txt", "src/app.ts"} {
		writeTreeFile(t, root, rel, "theirs\n")
	}
	for _, rel := range []string{"notes.txt", "logo.svg", "brand/colors.css", "brand/fonts/inter.txt", "sales.csv"} {
		writeTreeFile(t, desk, rel, "mine\n")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 8*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:explorer-file-docs", 8*time.Second)
	fileURL := func(dir, rel string) string {
		p := filepath.ToSlash(filepath.Join(dir, filepath.FromSlash(rel)))
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return (&url.URL{Scheme: "file", Path: p}).String()
	}
	uri := func(rel string) string { return fileURL(desk, rel) }
	holds := func(rel, want string) {
		t.Helper()
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err != nil || string(data) != want {
			t.Fatalf("%s holds %q: %v", rel, data, err)
		}
	}

	// drop lets files go on the view that takes them into dir. No test can make a drag in a real window, so there the app is told of the files.
	drop := func(on, dir string, uris ...string) {
		t.Helper()
		if fixture.Headless() {
			app.DropFiles(on, uris...)
			return
		}
		app.Post(func() { st.DropFiles(dir, uris, nil) })
	}
	if !fixture.Headless() {
		app.Press("id:explorer-file-docs")
	}

	// 1. On a folder that is closed: it opens, and the file that was there stays.
	drop("id:explorer-file-docs", "docs", uri("notes.txt"))
	app.WaitFor("text:Added notes (2).txt to docs", 10*time.Second)
	app.WaitFor("id:explorer-file-notes (2).txt", 5*time.Second)
	holds("docs/notes.txt", "theirs\n")
	holds("docs/notes (2).txt", "mine\n")
	app.Settle()
	app.Screenshot("explorer-drop/after")
	fixture.ExpireToasts(app)

	// 2. On a file: next to it. A folder comes with everything in it.
	drop("id:explorer-file-notes.txt", "docs", uri("brand"), uri("logo.svg"))
	app.WaitFor("text:Added 2 items to docs", 10*time.Second)
	app.WaitFor("id:explorer-file-brand", 5*time.Second)
	holds("docs/brand/fonts/inter.txt", "mine\n")
	holds("docs/logo.svg", "mine\n")
	fixture.ExpireToasts(app)

	// 3. On the panel: into the workspace. What cannot be read says so and can be tried again.
	if os.Getuid() != 0 {
		sales := filepath.Join(desk, "sales.csv")
		if err := os.Chmod(sales, 0); err != nil {
			t.Fatal(err)
		}
		drop("id:right-explorer", "", uri("sales.csv"), uri("logo.svg"))
		app.WaitFor("text:1 item was not added", 10*time.Second)
		app.WaitFor("text:sales.csv: permission denied", 3*time.Second)
		// The open folder shows its own logo.svg as well.
		app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:explorer-file-logo.svg >> nth=1") })
		app.Settle()
		app.Screenshot("explorer-drop/after-failed")
		if err := os.Chmod(sales, 0o600); err != nil {
			t.Fatal(err)
		}
		app.Press("id:explorer-copy-retry")
		app.WaitForGone("id:explorer-copy", 10*time.Second)
		app.WaitFor("id:explorer-file-sales.csv", 5*time.Second)
		holds("sales.csv", "mine\n")
		fixture.ExpireToasts(app)
	}

	// 4. The menu of a folder picks files for it.
	if fixture.Headless() {
		app.PickFiles = func(nsgotest.FilePick) []core.File {
			return []core.File{{Name: "logo.svg", Path: filepath.Join(desk, "logo.svg")}}
		}
		app.Press("id:explorer-menu-src")
		app.WaitFor("id:explorer-add-files-in-src", 3*time.Second)
		app.Press("id:explorer-add-files-in-src")
		app.WaitFor("text:Added logo.svg to src", 10*time.Second)
		holds("src/logo.svg", "mine\n")
		fixture.ExpireToasts(app)
	}

	// 5. A file or a folder is dragged out of the list and of its tab. Let go where it lies, it stays the one it is.
	if fixture.Headless() {
		for row, rel := range map[string]string{"id:explorer-file-README.md": "README.md", "id:explorer-file-docs": "docs"} {
			if got := app.DragFilesOut(row, core.DragCopied); len(got) != 1 || got[0] != filepath.Join(root, rel) {
				t.Fatalf("dragging %s carries %q", rel, got)
			}
		}
		app.DropFiles("id:explorer-file-README.md", fileURL(root, "README.md"))
		app.DropFiles("id:explorer-file-docs", fileURL(root, "docs"))
		// A drop that does copy ends after those two, which are done one after another.
		app.DropFiles("id:explorer-file-src", fileURL(root, "package.json"))
		app.WaitFor("text:Added package.json to src", 10*time.Second)
		holds("src/package.json", "theirs\n")
		for _, rel := range []string{"README (2).md", "docs/docs"} {
			if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
				t.Fatalf("a drop where it was made %s", rel)
			}
		}
		fixture.ExpireToasts(app)
		app.Press("id:explorer-file-README.md")
		app.WaitFor("id:editor-tab-README.md", 5*time.Second)
		if got := app.DragFilesOut("id:editor-tab-README.md", core.DragCopied); len(got) != 1 || got[0] != filepath.Join(root, "README.md") {
			t.Fatalf("dragging the tab carries %q", got)
		}
	}

	// 6. A copy that takes longer shows where it is, only with its own workspace.
	app.Post(func() {
		st.FileCopies.Set([]state.FileCopy{
			{ID: 1, HostID: st.ActiveHostID.GetUntracked(), WorkspaceID: ws.Workspace.ID, Name: "walkthrough.mov", Done: 2, Files: 5, Sent: 90 << 20, Bytes: 210 << 20},
			{ID: 2, HostID: st.ActiveHostID.GetUntracked(), WorkspaceID: "another", Name: "other.mov", Files: 1, Bytes: 1},
		})
	})
	app.WaitFor("text:walkthrough.mov · 3 of 5", 3*time.Second)
	if app.Exists("text:/other.mov/") {
		t.Fatal("the copy of another workspace shows")
	}
	app.Settle()
	app.Screenshot("explorer-drop/after-progress")
}
