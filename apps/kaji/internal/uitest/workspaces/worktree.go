//go:build !js

package workspaces

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedLifecycleRepo creates a demo git repository whose committed paseo.json declares worktree setup and teardown commands.
func seedLifecycleRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acme-shop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"README.md": "# Acme Shop\n",
		"paseo.json": `{
  "worktree": {
    "setup": ["echo Installing dependencies", "echo Seeding demo database && echo done"],
    "teardown": "echo Stopping demo database"
  },
  "scripts": {
    "web": {"type": "service", "command": "echo serving"}
  }
}
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"add", "-A"}, {"commit", "-m", "chore: bootstrap acme shop"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@example.com", "GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func dialTestClient(t *testing.T, d *server.Daemon) *client.Client {
	t.Helper()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func WorktreeLifecycleVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)

	repo := seedLifecycleRepo(t)
	cl := dialTestClient(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "acme-shop"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Title: "checkout-flow", CreateWorktree: true, BranchName: "feat/checkout-flow"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := created.Workspace.ID

	// 1. Repository setup commands wait for approval: banner + pending commands in the Scripts pane.
	app.WaitFor("id:ws-row-"+wsID, 5*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("id:workspace-setup-banner", 5*time.Second)
	app.Settle()
	app.Screenshot("after-01-setup-blocked-banner")
	app.Press("id:btn-setup-details")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:workspace-setup-pending", 3*time.Second)
	app.Settle()
	app.Screenshot("after-02-setup-blocked-panel")

	// 2. Approving runs setup with per-command status and logs.
	app.Press("id:btn-setup-run")
	app.WaitFor("id:setup-command-2", 10*time.Second)
	app.WaitForGone("id:workspace-setup-pending", 10*time.Second)
	app.WaitForGone("id:workspace-setup-banner", 10*time.Second)
	app.Press("id:setup-command-toggle-1")
	app.Settle()
	app.Screenshot("after-03-setup-completed")

	// 3. Archiving with worktree removal runs teardown; the removed worktree can be restored on its branch.
	if _, err := cl.ArchiveWorkspace(ctx, wsID, true, true); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:workspace-recovery-banner", 10*time.Second)
	app.WaitFor("id:btn-restore-worktree", 5*time.Second)
	app.Settle()
	app.Screenshot("after-04-archived-worktree-restore")
	app.Press("id:btn-restore-worktree")
	app.WaitForGone("id:workspace-recovery-banner", 10*time.Second)
	app.WaitForGone("id:archived-workspace-banner", 5*time.Second)
	if _, err := os.Stat(filepath.Join(created.Workspace.Cwd, "paseo.json")); err != nil {
		t.Fatalf("expected the worktree to be restored: %v", err)
	}
	app.WaitFor("id:explorer-file-paseo.json", 5*time.Second)
	app.Settle()
	app.Screenshot("after-05-worktree-restored")
}

// WorktreeRemovalTold archives a worktree whose teardown fails: the app says why the worktree is still there, and Retry deletes it once the teardown works.
func WorktreeRemovalTold(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 5*time.Second)
	repo := filepath.Join(t.TempDir(), "acme-shop")
	stopped := filepath.Join(repo, ".git", "database-stopped")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{"worktree": map[string]any{"teardown": `test -f "$(git rev-parse --git-common-dir)/database-stopped" || { echo The demo database is still running; exit 1; }`}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "paseo.json"), config, 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "chore: bootstrap acme shop")
	cl := dialTestClient(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "checkout-flow", CreateWorktree: true, BranchName: "feat/checkout-flow"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if _, err := cl.RunWorkspaceSetup(ctx, ws.ID); err != nil {
		t.Fatal(err)
	}
	row := "id:ws-row-" + ws.ID
	app.WaitFor(row, 5*time.Second)
	app.RightClick(row)
	app.Press("id:ws-menu-archive-" + ws.ID)
	app.WaitFor("text:Undo", 10*time.Second)
	// The undo window is the archive toast's lifetime, which runs on the app's clock.
	fixture.ExpireToasts(app)
	app.WaitFor("text:Couldn't delete the worktree of checkout-flow", 10*time.Second)
	app.WaitFor("text:/The demo database is still running/", 3*time.Second)
	app.WaitFor("text:Retry", 3*time.Second)
	// The toast slides in, and in a real window the clock moves only as the test moves it.
	app.Advance(time.Second)
	app.Screenshot("worktree-removal-01-failed")
	if _, err := os.Stat(filepath.Join(ws.Cwd, "paseo.json")); err != nil {
		t.Fatalf("a failed teardown lost files: %v", err)
	}

	if err := os.WriteFile(stopped, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("text:Retry")
	app.WaitUntil(10*time.Second, func() bool { _, err := os.Stat(ws.Cwd); return os.IsNotExist(err) })
	// The toast slides out.
	app.Advance(time.Second)
	app.WaitForGone("text:Couldn't delete the worktree of checkout-flow", 5*time.Second)
}
