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
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedSharedDirsRepo creates a demo repository that ignores node_modules, .env and *.db, declares a tracked directory as shared (which setup reports as skipped), and has installed dependencies and a .env in its main checkout.
func seedSharedDirsRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme-store")
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Acme Store\n")
	write(".gitignore", "node_modules/\n.env\n*.db\n")
	write("kaji.yaml", "worktree:\n  sharedDirectories:\n    - docs\n")
	write("docs/guide.md", "# Guide\n")
	write("package.json", "{}\n")
	write("uv.lock", "version = 1\n")
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "-A"}, {"commit", "-m", "chore: bootstrap acme store"}} {
		fixture.RunGitT(t, dir, args...)
	}
	write("node_modules/react/index.js", "module.exports = {}\n")
	write(".env", "API_URL=https://api.acme.example\n")
	return dir
}

func WorktreeSharedDirsAtRiskVisual(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 3*time.Second)

	repo := seedSharedDirsRepo(t)
	cl := dialTestClient(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "acme-store"})
	if err != nil {
		t.Fatal(err)
	}
	proj.SharedPaths = []string{"node_modules"}
	if _, err := cl.UpdateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	risky, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Title: "checkout-env", CreateWorktree: true, BranchName: "feat/checkout-env"})
	if err != nil {
		t.Fatal(err)
	}
	clean, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Title: "search-index", CreateWorktree: true, BranchName: "feat/search-index"})
	if err != nil {
		t.Fatal(err)
	}
	riskyRow, cleanRow := "id:ws-row-"+risky.Workspace.ID, "id:ws-row-"+clean.Workspace.ID
	if _, err := os.Stat(filepath.Join(risky.Workspace.Cwd, "node_modules", "react", "index.js")); err != nil {
		t.Fatalf("expected node_modules shared into the new worktree: %v", err)
	}

	// 1. The setup panel reports each shared directory: linked, or skipped with the reason.
	app.WaitFor(riskyRow, 5*time.Second)
	app.Press(riskyRow)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:setup-shared-node_modules", 10*time.Second)
	app.WaitFor("id:setup-shared-docs", 3*time.Second)
	app.WaitFor("text:Skipped: already in the worktree", 3*time.Second)
	app.Settle()
	app.Screenshot("after-01-setup-shared-directories")

	// 2. The project's own shared directories are edited in project settings.
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.WaitFor("id:projects-shared-paths", 3*time.Second)
	app.Settle()
	app.Screenshot("after-02-project-shared-directories")

	// The empty setup command is offered the install command of the repository's lockfile, and a press fills it in.
	app.WaitFor("id:projects-setup-suggestion", 3*time.Second)
	app.Screenshot("after-02b-setup-suggestion")
	app.Press("id:projects-setup-suggestion")
	app.WaitForGone("id:projects-setup-suggestion", 3*time.Second)
	if got := app.Find("id:projects-setup").Text; got != "uv sync" {
		t.Fatalf("setup command after the press = %q", got)
	}

	// 3. A session edited .env and created a local database: archiving names them and offers Archive anyway.
	for rel, body := range map[string]string{".env": "API_URL=http://localhost:4000\n", "data/orders.db": "orders\n"} {
		p := filepath.Join(risky.Workspace.Cwd, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app.RightClick(riskyRow)
	app.Press("id:ws-menu-archive-" + risky.Workspace.ID)
	app.WaitFor("id:archive-confirm-dialog", 10*time.Second)
	app.WaitFor("text:2 local files not in the main checkout: .env, data/", 3*time.Second)
	app.WaitFor("text:Archive anyway", 3*time.Second)
	app.Settle()
	app.Screenshot("after-03-archive-confirm-local-files")
	app.Key("escape")
	app.WaitForGone("id:archive-confirm-dialog", 3*time.Second)
	if _, err := os.Stat(filepath.Join(risky.Workspace.Cwd, ".env")); err != nil {
		t.Fatalf("cancelling the confirmation touched the worktree: %v", err)
	}

	// 4. Bulk archive lists the at-risk workspace only; Archive anyway removes both worktrees but never the shared node_modules.
	app.PressWith(riskyRow, core.Modifiers{Shift: true})
	app.WaitFor("id:sidebar-selection-bar", 3*time.Second)
	app.PressWith(cleanRow, core.Modifiers{Shift: true})
	app.Press("id:btn-selection-archive")
	app.WaitFor("id:bulk-archive-dialog", 10*time.Second)
	app.WaitFor("text:checkout-env: 2 local files not in the main checkout: .env, data/", 3*time.Second)
	for _, text := range app.Texts() {
		if strings.HasPrefix(text, "search-index:") {
			t.Fatalf("a workspace with nothing at risk is listed: %q", text)
		}
	}
	app.Settle()
	app.Screenshot("after-04-bulk-archive-local-files")
	app.Press("id:bulk-archive-confirm")
	app.WaitForGone(riskyRow, 5*time.Second)
	app.WaitForGone(cleanRow, 5*time.Second)
	// The worktrees go once the undo window, the archive toast's lifetime on the app's clock, has passed.
	app.Advance(7 * time.Second)
	if !fixture.PollSettle(app, 20*time.Second, func() bool {
		_, errA := os.Stat(risky.Workspace.Cwd)
		_, errB := os.Stat(clean.Workspace.Cwd)
		return os.IsNotExist(errA) && os.IsNotExist(errB)
	}) {
		t.Fatal("worktrees still on disk after the undo window passed")
	}
	if _, err := os.Stat(filepath.Join(repo, "node_modules", "react", "index.js")); err != nil {
		t.Fatalf("archiving deleted the shared node_modules: %v", err)
	}
}
