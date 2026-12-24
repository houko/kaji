//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGitServiceStatusDiffCommitsWorktree(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(ctx, repo, "config", "user.email", "test@kaji.dev")
	_, _ = runGit(ctx, repo, "config", "user.name", "Kaji Test")

	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "commit", "-m", "initial commit"); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if !svc.IsGitRepo(ctx, repo) {
		t.Fatal("expected IsGitRepo true")
	}

	// Modify file and add untracked file.
	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("todo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := svc.Status(ctx, repo, "main")
	if !st.Dirty || st.Branch != "main" || st.ModifiedCount != 1 || st.Untracked != 1 {
		t.Fatalf("unexpected git status: %+v", st)
	}

	diffs, err := svc.Diff(ctx, repo, protocol.DiffModeWorkingTree, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diff files, got %d", len(diffs))
	}

	commits, err := svc.Commits(ctx, protocol.CheckoutCommitsRequest{Cwd: repo, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Subject != "initial commit" {
		t.Fatalf("unexpected commits: %+v", commits)
	}

	// Create and remove worktree.
	wtDir, err := svc.CreateWorktree(ctx, repo, "feat/test-wt", "main", filepath.Join(tmp, "wt-1"))
	if err != nil {
		t.Fatal(err)
	}
	if !svc.IsGitRepo(ctx, wtDir) {
		t.Fatal("expected worktree to be a git repo")
	}
	if err := svc.RemoveWorktree(ctx, repo, wtDir, true); err != nil {
		t.Fatal(err)
	}
}

func TestAutoBranchNamesDoNotCollide(t *testing.T) {
	for _, title := range []string{"Lead", "A long task title that does not fit into a directory name"} {
		a, b := AutoBranchName(title), AutoBranchName(title)
		if a == b || defaultWorktreeDir("/repo", a) == defaultWorktreeDir("/repo", b) {
			t.Errorf("two tasks named %q share a branch or directory: %s and %s", title, a, b)
		}
	}
}
