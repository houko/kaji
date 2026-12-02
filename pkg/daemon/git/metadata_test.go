//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func initMetadataRepo(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@kaji.dev"},
		{"config", "user.name", "Kaji Test"},
	} {
		if _, err := runGit(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "commit", "-m", "initial"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestCommitDiffPrefersStagedChanges(t *testing.T) {
	ctx := context.Background()
	repo := initMetadataRepo(t)
	svc := NewService()

	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nfunc Hello() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("+one\n++two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	all, err := svc.PendingCommitDiff(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Files) != 2 || all.Files[0].Path != "app.go" || all.Files[0].Change != "M" || all.Files[0].Additions != 2 {
		t.Fatalf("uncommitted files: %+v", all.Files)
	}
	if all.Files[1].Path != "notes.md" || all.Files[1].Change != "A" || all.Files[1].Additions != 2 {
		t.Fatalf("untracked file: %+v", all.Files[1])
	}
	if !strings.Contains(all.Patch, "func Hello()") || !strings.Contains(all.Patch, "+++two") {
		t.Fatalf("patch misses changes: %s", all.Patch)
	}

	if svc.HasStagedChanges(ctx, repo) {
		t.Fatal("nothing is staged yet")
	}
	if _, err := runGit(ctx, repo, "add", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if !svc.HasStagedChanges(ctx, repo) {
		t.Fatal("notes.md is staged")
	}
	staged, err := svc.PendingCommitDiff(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(staged.Files) != 1 || staged.Files[0].Path != "notes.md" || strings.Contains(staged.Patch, "func Hello()") {
		t.Fatalf("staged diff must only describe the index: %+v\n%s", staged.Files, staged.Patch)
	}
}

func TestBranchDiffAndRename(t *testing.T) {
	ctx := context.Background()
	repo := initMetadataRepo(t)
	svc := NewService()
	if _, err := runGit(ctx, repo, "checkout", "-b", "kaji/placeholder-1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "feature.go"), []byte("package app\n\nconst Feature = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "commit", "-m", "feature"); err != nil {
		t.Fatal(err)
	}
	diff, err := svc.BranchDiff(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "feature.go" || diff.Files[0].Change != "A" || !strings.Contains(diff.Patch, "Feature = true") {
		t.Fatalf("branch diff: %+v\n%s", diff.Files, diff.Patch)
	}

	if got := svc.CurrentBranch(ctx, repo); got != "kaji/placeholder-1" {
		t.Fatalf("current branch = %q", got)
	}
	if !svc.LocalBranchExists(ctx, repo, "main") || svc.LocalBranchExists(ctx, repo, "feat/x") {
		t.Fatal("LocalBranchExists mismatch")
	}
	if err := svc.RenameCurrentBranch(ctx, repo, "Bad Name"); err == nil {
		t.Fatal("invalid names must be rejected")
	}
	if err := svc.RenameCurrentBranch(ctx, repo, "feat/feature-flag"); err != nil {
		t.Fatal(err)
	}
	if got := svc.CurrentBranch(ctx, repo); got != "feat/feature-flag" {
		t.Fatalf("renamed branch = %q", got)
	}
}

func TestValidateBranchSlugGeneratedNames(t *testing.T) {
	for _, ok := range []string{"feat/add-login", "fix-123", "a"} {
		if err := ValidateBranchSlug(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Feat/x", "has space", "-lead", "trail-", "a--b", "a//b", "/a", strings.Repeat("a", 101)} {
		if ValidateBranchSlug(bad) == nil {
			t.Errorf("%q must be invalid", bad)
		}
	}
}

func TestBranchDiffWithoutMergeBaseExcludesWorkingTree(t *testing.T) {
	ctx := context.Background()
	repo := initMetadataRepo(t)
	svc := NewService()
	if _, err := runGit(ctx, repo, "checkout", "--orphan", "kaji/orphan-1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nconst Orphan = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "commit", "-m", "orphan"); err != nil {
		t.Fatal(err)
	}
	// An uncommitted edit must not leak into the PR diff.
	if err := os.WriteFile(filepath.Join(repo, "app.go"), []byte("package app\n\nconst Uncommitted = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := svc.BranchDiff(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "app.go" || !strings.Contains(diff.Patch, "Orphan = true") || strings.Contains(diff.Patch, "Uncommitted") {
		t.Fatalf("branch diff without merge base: %+v\n%s", diff.Files, diff.Patch)
	}
}

func TestCommitDiffListsLargeUntrackedFileWithoutPatch(t *testing.T) {
	ctx := context.Background()
	repo := initMetadataRepo(t)
	svc := NewService()
	big := strings.Repeat("line\n", maxUntrackedPatchBytes/5+10)
	if err := os.WriteFile(filepath.Join(repo, "dump.txt"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := svc.PendingCommitDiff(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Files) != 1 || diff.Files[0].Path != "dump.txt" || diff.Files[0].Change != "A" || strings.Contains(diff.Patch, "dump.txt") {
		t.Fatalf("large untracked file: %+v, patch %d bytes", diff.Files, len(diff.Patch))
	}
}
