//go:build !js

package git

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestBranchProgress(t *testing.T) {
	_, dir, _ := moveRepos(t)
	s := NewService()
	mustGit(t, dir, "checkout", "--quiet", "-b", "feat/x")
	writeFile(t, filepath.Join(dir, "a.go"), "package app\n\nvar A = 1\n")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "--quiet", "-m", "one")
	mustGit(t, dir, "commit", "--quiet", "--allow-empty", "-m", "two")
	// Pushing does not make the branch less far ahead of its base.
	mustGit(t, dir, "push", "--quiet", "-u", "origin", "feat/x")
	writeFile(t, filepath.Join(dir, "app.go"), "package app\n\nvar B = 1\n")
	writeFile(t, filepath.Join(dir, "new.go"), "package app\n")

	branch, got, err := s.BranchProgress(t.Context(), dir, "main")
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feat/x" || got.CommitsAhead != 2 || got.FilesChanged != 3 || got.Uncommitted != 2 || got.Additions != 5 || got.ReadAt.IsZero() {
		t.Errorf("%s: %+v; want 2 commits, 3 files of which 2 are not committed, 5 lines", branch, got)
	}
	if _, _, err := s.BranchProgress(t.Context(), t.TempDir(), ""); !errors.Is(err, ErrNotRepository) {
		t.Errorf("a plain directory: %v", err)
	}
}
