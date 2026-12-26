//go:build !js

package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// shopFolder is a folder with the repositories web and services/billing, and what a project keeps beside them.
func shopFolder(t *testing.T) string {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "shop")
	for name, text := range map[string]string{
		"AGENTS.md": "Run make first.\n", "compose.yaml": "services: {}\n", ".env": "PORT=1\n", "services/README.md": "Services\n",
		".claude/skills/ship.md": "Ship it.\n", "node_modules/left/index.js": "x\n", "web/a.txt": "one\n", "web/.gitignore": ".env\n", "services/billing/b.txt": "one\n",
	} {
		file := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for repo, branch := range map[string]string{"web": "main", "services/billing": "trunk"} {
		dir := filepath.Join(folder, filepath.FromSlash(repo))
		lifecycleGit(t, dir, "init", "-q", "-b", branch)
		lifecycleGit(t, dir, "add", "-A")
		lifecycleGit(t, dir, "commit", "-q", "-m", "Start")
	}
	return folder
}

func branchOf(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "branch", "--show-current").Output()
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	return strings.TrimSpace(string(out))
}

func TestWorktreeOfEveryRepositoryInAFolder(t *testing.T) {
	cl, _ := arenaDaemon(t)
	ctx := t.Context()
	folder := shopFolder(t)
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: folder, CreateWorktree: true, BranchName: "feat/totals"})
	if err != nil {
		t.Fatal(err)
	}
	ws := resp.Workspace
	repos := []string{"services/billing", "web"}
	if ws.Kind != protocol.WorkspaceKindDirectory || ws.Branch != "feat/totals" || !slices.Equal(ws.RepositoryWorktrees, repos) || !ws.OwnsWorktree() || ws.OriginalWorkDir != folder || ws.Cwd == folder {
		t.Fatalf("workspace = %+v", ws)
	}
	at := func(name string) string { return filepath.Join(ws.Cwd, filepath.FromSlash(name)) }
	for _, rel := range repos {
		if b := branchOf(t, at(rel)); b != "feat/totals" {
			t.Fatalf("%s is on %q", rel, b)
		}
	}
	if b := branchOf(t, filepath.Join(folder, "web")); b != "main" {
		t.Fatalf("the folder itself moved to %q", b)
	}
	for _, name := range []string{"AGENTS.md", "compose.yaml", ".env", "services/README.md", ".claude/skills/ship.md"} {
		if _, err := os.Stat(at(name)); err != nil {
			t.Errorf("%s was not copied: %v", name, err)
		}
	}
	if _, err := os.Stat(at("node_modules")); err == nil {
		t.Error("dependencies were copied")
	}
	list, err := cl.FolderRepositories(ctx, protocol.FolderRepositoriesRequest{Cwd: ws.Cwd})
	if err != nil || len(list.Repositories) != 2 || list.Repositories[0].Status.Branch != "feat/totals" {
		t.Fatalf("repositories of the new folder = %+v, %v", list, err)
	}

	// Nothing goes while one of them has work of its own.
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(at(name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(want string) {
		t.Helper()
		if _, err := cl.ArchiveWorkspaceWithWorktree(ctx, ws.ID, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("archive = %v, want one about %q", err, want)
		}
		for _, rel := range repos {
			if _, err := os.Stat(at(rel)); err != nil {
				t.Fatalf("a refused archive removed %s", rel)
			}
		}
	}
	write("web/a.txt", "two\n")
	if insp, err := cl.InspectWorkspaceArchive(ctx, ws.ID); err != nil || !insp.UncommittedChanges {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}
	refused("uncommitted changes")
	lifecycleGit(t, at("web"), "commit", "-qam", "Round")
	write("web/.env", "KEY=2\n")
	write("AGENTS.md", "Run make twice.\n")
	insp, err := cl.InspectWorkspaceArchive(ctx, ws.ID)
	if err != nil || insp.UncommittedChanges || insp.LocalFiles.Total != 2 || !slices.Contains(insp.LocalFiles.Unsaved, "web/.env") || !slices.Contains(insp.LocalFiles.Unsaved, "AGENTS.md") {
		t.Fatalf("inspection = %+v, %v", insp, err)
	}
	refused("not in the main checkout")
	if err := os.Remove(at("web/.env")); err != nil {
		t.Fatal(err)
	}
	write("AGENTS.md", "Run make first.\n")

	// A repository of it that is a workspace of its own keeps the folder.
	inner, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: at("web")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.ArchiveWorkspaceWithWorktree(ctx, ws.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(at("web")); err != nil {
		t.Fatal("the folder went although a workspace is in it")
	}
	if _, err := cl.UndoArchiveWorkspace(ctx, ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.ArchiveWorkspace(ctx, inner.Workspace.ID, false, false); err != nil {
		t.Fatal(err)
	}

	gone := func() {
		t.Helper()
		if _, err := cl.ArchiveWorkspaceWithWorktree(ctx, ws.ID, false); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			if _, err := os.Stat(ws.Cwd); os.IsNotExist(err) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the folder of worktrees is still there")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	gone()
	if _, err := os.Stat(filepath.Join(folder, "web", "a.txt")); err != nil {
		t.Fatalf("the repositories themselves: %v", err)
	}

	// The branches stayed, so the folder comes back with the work on them.
	restored, err := cl.UndoArchiveWorkspace(ctx, ws.ID)
	if err != nil || restored.Archived {
		t.Fatalf("restore = %+v, %v", restored, err)
	}
	if text, err := os.ReadFile(at("web/a.txt")); err != nil || string(text) != "two\n" {
		t.Fatalf("a.txt = %q, %v", text, err)
	}
	if text, err := os.ReadFile(at("AGENTS.md")); err != nil || string(text) != "Run make first.\n" {
		t.Fatalf("AGENTS.md = %q, %v", text, err)
	}
	gone()
}

func TestFolderWorktreesAreMadeTogether(t *testing.T) {
	cl, _ := arenaDaemon(t)
	folder := shopFolder(t)
	web := filepath.Join(folder, "web")
	lifecycleGit(t, web, "checkout", "-q", "-b", "taken")
	_, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: folder, CreateWorktree: true, BranchName: "taken"})
	if err == nil || !strings.Contains(err.Error(), "web: ") {
		t.Fatalf("a branch that is checked out in one of them = %v", err)
	}
	billing := filepath.Join(folder, "services", "billing")
	if out, err := exec.Command("git", "-C", billing, "branch", "--list", "taken").Output(); err != nil || len(out) > 0 {
		t.Errorf("the other repository kept the new branch: %q, %v", out, err)
	}
	if out, err := exec.Command("git", "-C", billing, "worktree", "list").Output(); err != nil || strings.Count(string(out), "\n") != 1 {
		t.Errorf("the other repository kept its worktree: %q, %v", out, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(folder)); err != nil || len(entries) != 1 {
		t.Errorf("beside the folder: %v, %v", entries, err)
	}
	if b := branchOf(t, web); b != "taken" {
		t.Errorf("web is on %q", b)
	}

	// A pull request belongs to one repository, and a folder without any has nothing to make a worktree of.
	for _, req := range []protocol.CreateWorkspaceRequest{{Cwd: folder, CreateWorktree: true, PRNumber: 7}, {Cwd: t.TempDir(), CreateWorktree: true}} {
		if _, err := cl.CreateWorkspace(t.Context(), req); err == nil || !strings.Contains(err.Error(), "is not a Git repository, which a worktree needs") {
			t.Errorf("%+v = %v", req, err)
		}
	}
}
