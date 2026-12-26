//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeTreeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ExplorerTreeMarksAndMergedFolders covers the file tree of a workspace that is a folder of a repository: files with names Git quotes keep their marks, a mark follows the file while its row stays, and folders that only hold the next one share a row, which stays open when it splits and whose menu acts on the innermost folder.
func ExplorerTreeMarksAndMergedFolders(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	root := filepath.Join(repo, "apps", "web")
	const button = "src/components/button"
	for _, rel := range []string{"README.md", "package.json", "使用说明.md", "release notes.md", button + "/Button.tsx", button + "/Button.css"} {
		writeTreeFile(t, root, rel, "first version\n")
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	writeTreeFile(t, root, "使用说明.md", "second version\n")
	writeTreeFile(t, root, "release notes.md", "second version\n")
	writeTreeFile(t, root, button+"/Button.tsx", "second version\n")
	writeTreeFile(t, root, "新功能/草稿.md", "draft\n")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 8*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workspace-surface", 8*time.Second)

	// 1. Every changed file is marked, and the folders that only hold the next one are one row.
	app.WaitFor("id:explorer-file-使用说明.md >> text:/^M$/", 8*time.Second)
	app.WaitFor("id:explorer-file-release notes.md >> text:/^M$/", 3*time.Second)
	app.WaitFor("id:explorer-file-新功能 >> text:/^\\?$/", 3*time.Second)
	app.WaitFor("id:explorer-file-"+button+" >> text:/^M$/", 3*time.Second)
	if app.Exists("id:explorer-file-README.md >> text:/^M$/") {
		t.Fatal("an unchanged file is marked")
	}
	app.Press("id:explorer-file-" + button)
	app.WaitFor("id:explorer-file-Button.tsx >> text:/^M$/", 5*time.Second)
	app.Press("id:explorer-file-新功能")
	app.WaitFor("id:explorer-file-草稿.md >> text:/^\\?$/", 5*time.Second)
	app.Settle()
	app.Screenshot("explorer-tree/after")

	// 2. The mark of a row that is already there follows its file.
	writeTreeFile(t, root, "README.md", "second version\n")
	app.WaitFor("id:explorer-file-README.md >> text:/^M$/", 10*time.Second)

	// 3. The menu of a merged row acts on its innermost folder, named above the field.
	app.Press("id:explorer-menu-" + button)
	app.Press("id:explorer-new-file-in-" + button)
	app.WaitFor("id:explorer-create-bar >> text:"+button+"/", 3*time.Second)
	app.Press("id:explorer-create-bar >> label:Cancel")
	app.WaitForGone("id:explorer-create-bar", 3*time.Second)

	// 4. A copy of the innermost folder splits the row; both parts stay open, so the files under them stay in view.
	app.Press("id:explorer-menu-" + button)
	app.Press("id:explorer-duplicate-" + button)
	app.WaitFor("id:explorer-file-src/components", 8*time.Second)
	app.WaitFor("id:explorer-file-button", 5*time.Second)
	app.WaitFor("id:explorer-file-button copy", 5*time.Second)
	app.WaitFor("id:explorer-file-Button.tsx", 5*time.Second)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(button+" copy"), "Button.tsx")); err != nil {
		t.Fatal(err)
	}

	// 5. One press closes a merged row with everything in it, and it is still closed once it merges again.
	app.Press("id:explorer-file-src/components")
	app.WaitForGone("id:explorer-file-button", 3*time.Second)
	if err := os.RemoveAll(filepath.Join(root, filepath.FromSlash(button+" copy"))); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:explorer-file-"+button, 10*time.Second)
	if app.Exists("id:explorer-file-Button.tsx") {
		t.Fatal("a closed row opened when it merged with an open folder inside it")
	}
}

// PhoneFilesMergedFolders covers the phone's files, one folder at a time: a row of merged folders opens the innermost one, and back returns to the list the row was on.
func PhoneFilesMergedFolders(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "docs/guide/intro/start.md", "# Start\n")
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-docs/guide/intro", 8*time.Second)
	app.Settle()
	app.Screenshot("explorer-tree/after-phone")
	app.Press("id:explorer-entry-docs/guide/intro")
	app.WaitFor("id:explorer-entry-start.md", 5*time.Second)
	app.Back()
	app.WaitFor("id:explorer-entry-README.md", 5*time.Second)
}

// PhoneFilesAreReadOnly opens a file from the phone's list: who works on the workspace leads to what there is to see and approve, and nothing there or in the file changes it.
func PhoneFilesAreReadOnly(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "cart.go", "package cart\n")
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	for _, kind := range []string{"terminal", "scripts", "design"} {
		if app.Exists("id:contact-pane-" + kind) {
			t.Errorf("the phone offers the desktop's %s", kind)
		}
	}
	app.ScrollIntoView("id:contact-pane-editor")
	app.Settle()
	app.Screenshot("phone-files/contact")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-menu-cart.go", 8*time.Second)
	app.Press("id:explorer-menu-cart.go")
	app.WaitFor("id:explorer-copy-path", 3*time.Second)
	for _, id := range []string{"explorer-new", "explorer-rename", "explorer-duplicate", "explorer-delete"} {
		if app.Exists("id:" + id) {
			t.Errorf("the phone's files offer %s", id)
		}
	}
	app.Settle()
	app.Screenshot("phone-files/menu")
	app.Back()
	app.WaitForGone("id:explorer-copy-path", 3*time.Second)
	app.Press("id:explorer-entry-cart.go")
	app.WaitFor("id:code-editor", 8*time.Second)
	app.Settle()
	app.Screenshot("phone-files/file")
	app.Press("id:editor-more")
	app.WaitFor("id:editor-find-toggle", 3*time.Second)
	if app.Exists("id:editor-revert") || app.Exists("id:editor-save") {
		t.Error("the phone offers to change the file")
	}
}

// ExplorerRenameKeepsTakenNames covers renaming a file to the name of another: both files stay as they were, the field keeps the name with the reason under it, and a corrected name goes through.
func ExplorerRenameKeepsTakenNames(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 1280, 800, core.IdiomDesktop)
	root := ws.Workspace.Cwd
	writeTreeFile(t, root, "cart.go", "package cart\n")
	writeTreeFile(t, root, "checkout.go", "package checkout\n")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:atelier-files", 5*time.Second)
	app.Press("id:atelier-files")
	app.WaitFor("id:explorer-file-cart.go", 10*time.Second)
	app.WaitFor("id:explorer-file-checkout.go", 10*time.Second)

	app.Press("id:explorer-menu-cart.go")
	app.Press("id:explorer-rename-cart.go")
	app.WaitFor("id:explorer-rename-input", 3*time.Second)
	app.Clear("id:explorer-rename-input")
	app.Type("id:explorer-rename-input", "checkout.go")
	app.Press("id:explorer-rename-bar >> label:Save")
	app.WaitFor("id:explorer-rename-error >> text:/already exists/", 5*time.Second)
	if got := app.Find("id:explorer-rename-input").Text; got != "checkout.go" {
		t.Fatalf("the refused name became %q", got)
	}
	filesUnchanged(t, root)
	app.Settle()
	app.Screenshot("explorer-rename/taken")

	app.Clear("id:explorer-rename-input")
	app.Type("id:explorer-rename-input", "basket.go")
	app.Press("id:explorer-rename-bar >> label:Save")
	app.WaitForGone("id:explorer-rename-bar", 5*time.Second)
	app.WaitFor("id:explorer-file-basket.go", 8*time.Second)
}

func filesUnchanged(t *testing.T, root string) {
	t.Helper()
	for rel, want := range map[string]string{"cart.go": "package cart\n", "checkout.go": "package checkout\n"} {
		if b, err := os.ReadFile(filepath.Join(root, rel)); err != nil || string(b) != want {
			t.Fatalf("%s holds %q, %v", rel, b, err)
		}
	}
}
