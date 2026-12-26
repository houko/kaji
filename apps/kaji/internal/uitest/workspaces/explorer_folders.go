//go:build !js

package workspaces

import (
	"context"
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

// ExplorerFolders covers a further folder of a workspace: it is added by its path, its files open and are found like the workspace's own, a new one can be made in it, and it is taken out without a file being touched.
func ExplorerFolders(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	base, err := os.MkdirTemp("/tmp", "acme-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	root, lib := filepath.Join(base, "storefront"), filepath.Join(base, "design-system")
	writeTreeFile(t, root, "main.go", "package main\n")
	writeTreeFile(t, lib, "src/colors.css", ":root { --brand: teal }\n")
	writeTreeFile(t, lib, "src/type.css", ":root { --size: 14px }\n")
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "storefront"})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:explorer-file-main.go", 10*time.Second)
	app.Settle()
	app.Screenshot("explorer-folders/before")

	// 1. A path that is no folder is refused, and can be corrected.
	app.Press("id:btn-explorer-add-folder")
	app.WaitFor("id:explorer-folder-input", 3*time.Second)
	app.Type("id:explorer-folder-input", filepath.Join(base, "missing"))
	app.Press("id:explorer-folder-add")
	app.WaitFor("text:/no such file/", 5*time.Second)
	fixture.ExpireToasts(app)
	app.Clear("id:explorer-folder-input")
	app.Type("id:explorer-folder-input", lib)
	app.Press("id:explorer-folder-add")
	app.WaitFor("id:explorer-file-design-system", 10*time.Second)
	app.WaitForGone("id:explorer-folder-bar", 3*time.Second)

	// 2. Its files open by their full paths, also from a search.
	colors := filepath.ToSlash(filepath.Join(lib, "src", "colors.css"))
	app.Press("id:explorer-file-design-system")
	app.WaitFor("id:explorer-file-src", 5*time.Second)
	app.Press("id:explorer-file-src")
	app.WaitFor("id:explorer-file-colors.css", 5*time.Second)
	app.Press("id:explorer-file-colors.css")
	app.WaitUntil(5*time.Second, func() bool {
		return st.OpenFilePath.GetUntracked() == colors && strings.Contains(st.OpenFileContent.GetUntracked(), "--brand")
	})
	app.Settle()
	app.Screenshot("explorer-folders/after")
	app.Type("id:explorer-filter-input", "type")
	app.WaitFor("id:explorer-file-type.css", 5*time.Second)
	app.Clear("id:explorer-filter-input")
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)

	// 3. A new file lands in it.
	app.Press("id:explorer-menu-design-system")
	app.WaitFor("id:explorer-remove-folder-design-system", 3*time.Second)
	for _, id := range []string{"explorer-rename-design-system", "explorer-cut-design-system", "explorer-duplicate-design-system"} {
		if app.Exists("id:" + id) {
			t.Fatalf("a further folder offers %s", id)
		}
	}
	app.Press("id:explorer-new-file-in-design-system")
	app.WaitFor("id:explorer-new-file-input", 3*time.Second)
	app.Type("id:explorer-new-file-input", "NOTICE")
	app.Press("id:explorer-create-submit")
	app.WaitUntil(5*time.Second, func() bool { _, err := os.Stat(filepath.Join(lib, "NOTICE")); return err == nil })
	app.WaitFor("id:explorer-file-NOTICE", 5*time.Second)

	// 4. A change by somebody else shows.
	writeTreeFile(t, lib, "LICENSE", "MIT\n")
	app.WaitFor("id:explorer-file-LICENSE", 15*time.Second)

	// 5. Taken out, it leaves the tree and stays on the disk.
	app.Press("id:explorer-menu-design-system")
	app.WaitFor("id:explorer-remove-folder-design-system", 3*time.Second)
	app.Press("id:explorer-remove-folder-design-system")
	app.WaitForGone("id:explorer-file-design-system", 10*time.Second)
	if _, err := os.Stat(filepath.Join(lib, "src", "colors.css")); err != nil {
		t.Fatal(err)
	}
}
