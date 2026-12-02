//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMainRepoRootResolvesWorktreesAndSubdirs(t *testing.T) {
	ctx := context.Background()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@kaji.dev"},
		{"config", "user.name", "Kaji Test"},
		{"commit", "--allow-empty", "-m", "init"},
	} {
		if _, err := runGit(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	wt := filepath.Join(tmp, "wt-feature")
	if _, err := runGit(ctx, repo, "worktree", "add", "-b", "feature", wt); err != nil {
		t.Fatal(err)
	}

	s := NewService()
	for _, cwd := range []string{repo, filepath.Join(repo, "pkg", "sub"), wt} {
		got, ok := s.MainRepoRoot(ctx, cwd)
		if !ok || got != repo {
			t.Fatalf("MainRepoRoot(%s) = %q, %v; want %q", cwd, got, ok, repo)
		}
	}
	plain := filepath.Join(tmp, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MainRepoRoot(ctx, plain); ok {
		t.Fatal("a plain folder has no repository root")
	}
}
