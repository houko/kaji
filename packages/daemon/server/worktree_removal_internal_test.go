//go:build !js

package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An undo may land between the archive and the start of the removal it asked for; the worktree of the workspace that is active again must stay.
func TestWorktreeRemovalLeavesAWorkspaceRestoredMeanwhile(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@kaji.dev", "commit", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx := context.Background()
	created, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/cart"})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := d.archiveWorkspace(created.Workspace, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.undoArchiveWorkspace(ctx, archived.ID); err != nil {
		t.Fatal(err)
	}
	d.startWorktreeRemoval(archived, true)
	d.waitWorktreeRemoval(archived.ID)
	if !isDir(archived.Cwd) {
		t.Fatal("the worktree of an active workspace was deleted")
	}
}

// A repository of the folder may be opened as a workspace of its own after the archive looked who uses the folder; the folder stays then, whatever is in it.
func TestFolderRemovalLeavesAFolderOpenedMeanwhile(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "shop")
	for _, name := range []string{"api", "web"} {
		repo := filepath.Join(folder, name)
		if err := os.MkdirAll(repo, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@kaji.dev", "commit", "--allow-empty", "-m", "init"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = repo
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s", args, out)
			}
		}
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx := context.Background()
	created, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: folder, CreateWorktree: true, BranchName: "feat/cart"})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := d.archiveWorkspace(created.Workspace, false, false)
	if err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(archived.Cwd, "web")
	inner, err := d.createWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: web})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(web, "draft.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		if err := d.removeFolderWorktrees(ctx, archived, force); err != nil {
			t.Fatalf("force=%v: %v", force, err)
		}
		for _, name := range []string{"api/.git", "web/.git", "web/draft.txt"} {
			if _, err := os.Stat(filepath.Join(archived.Cwd, filepath.FromSlash(name))); err != nil {
				t.Fatalf("force=%v deleted %s of a folder that is in use", force, name)
			}
		}
	}
	if _, err := d.archiveWorkspace(inner.Workspace, false, false); err != nil {
		t.Fatal(err)
	}
	if err := d.removeFolderWorktrees(ctx, archived, true); err != nil || isDir(archived.Cwd) {
		t.Fatalf("the folder nobody uses any more is still there: %v", err)
	}
}
