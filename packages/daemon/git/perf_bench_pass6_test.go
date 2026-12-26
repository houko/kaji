//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func setupNestedRepoBench(b *testing.B, dirty bool) (string, *Service) {
	b.Helper()
	ctx := context.Background()
	root := b.TempDir()
	mainDir := filepath.Join(root, "main")
	originDir := filepath.Join(root, "origin.git")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		b.Fatal(err)
	}
	gitCmd := func(dir string, args ...string) {
		b.Helper()
		if _, err := runGit(ctx, dir, append([]string{"-c", "user.name=Bench", "-c", "user.email=bench@kaji.dev"}, args...)...); err != nil {
			b.Fatalf("git %v: %v", args, err)
		}
	}
	gitCmd(mainDir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(mainDir, ".gitignore"), []byte("node_modules/\ndist/\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	gitCmd(mainDir, "add", ".")
	gitCmd(mainDir, "commit", "-q", "-m", "init")
	gitCmd(mainDir, "clone", "-q", "--bare", ".", originDir)

	// Create 200 untracked/ignored subdirectories mimicking node_modules.
	for i := range 50 {
		pkgDir := filepath.Join(mainDir, "node_modules", fmt.Sprintf("pkg-%02d", i))
		for _, sub := range []string{"dist", "lib", "src"} {
			d := filepath.Join(pkgDir, sub)
			if err := os.MkdirAll(d, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, "index.js"), []byte("module.exports = 1;\n"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	// Create 3 nested git clones under dist/.
	for i := range 3 {
		cloneDir := filepath.Join(mainDir, "dist", fmt.Sprintf("tool-%d", i))
		gitCmd(mainDir, "clone", "-q", "-b", "main", originDir, cloneDir)
		if dirty && i == 1 {
			if err := os.WriteFile(filepath.Join(cloneDir, "README.md"), []byte("modified\n"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	return mainDir, NewService()
}

func BenchmarkNestedRepositories_Clean(b *testing.B) {
	dir, svc := setupNestedRepoBench(b, false)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := svc.NestedRepositories(ctx, dir)
		if got.Risky() {
			b.Fatalf("unexpected risky: %+v", got)
		}
	}
}

func BenchmarkNestedRepositories_Dirty(b *testing.B) {
	dir, svc := setupNestedRepoBench(b, true)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := svc.NestedRepositories(ctx, dir)
		if len(got.Unsaved) != 1 {
			b.Fatalf("unexpected unsaved: %+v", got)
		}
	}
}
