package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFolderWorktreeSources(t *testing.T) {
	root := t.TempDir()
	web := folderRepo(t, root, "web")
	folderRepo(t, root, "api")
	// It sorts before its repository, which is the one a worktree is made of all the same.
	mustGit(t, web, "worktree", "add", "-q", "-b", "feature", filepath.Join(root, "a-web-feature"))
	s := NewService()
	got, err := s.FolderWorktreeSources(context.Background(), root)
	if err != nil || !slices.Equal(got, []string{"api", "web"}) {
		t.Fatalf("sources = %v, %v", got, err)
	}
	if got, err := s.FolderWorktreeSources(context.Background(), t.TempDir()); err != nil || got != nil {
		t.Fatalf("an empty folder = %v, %v", got, err)
	}
	empty := filepath.Join(root, "new")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, empty, "init", "-q")
	if _, err := s.FolderWorktreeSources(context.Background(), root); err == nil || !strings.Contains(err.Error(), "new has no commit yet") {
		t.Fatalf("a repository without a commit = %v", err)
	}
	many := t.TempDir()
	for i := range folderWorktreesMax + 1 {
		folderRepo(t, many, string(rune('a'+i)))
	}
	if _, err := s.FolderWorktreeSources(context.Background(), many); err == nil || !strings.Contains(err.Error(), "more repositories") {
		t.Fatalf("too many = %v", err)
	}
}

func TestCopyBeside(t *testing.T) {
	folder, dir := t.TempDir(), t.TempDir()
	repos := []string{"services/billing", "web"}
	for _, r := range repos {
		if err := os.MkdirAll(filepath.Join(folder, filepath.FromSlash(r), ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sub := range []string{"docs/guide", "tools/clone/.git", "data"} {
		if err := os.MkdirAll(filepath.Join(folder, filepath.FromSlash(sub)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFolderFile(t, folder, "AGENTS.md", "Read the guide.\n")
	writeFolderFile(t, folder, "docs/guide/one.md", "One\n")
	writeFolderFile(t, folder, "services/Makefile", "all:\n")
	writeFolderFile(t, folder, "tools/clone/x.txt", "x\n")
	writeFolderFile(t, folder, "data/large.bin", strings.Repeat("x", besideFileBytes+1))
	links := map[string]string{"CLAUDE.md": "AGENTS.md", "large": filepath.Join("data", "large.bin")}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(folder, name)); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	s := NewService()
	left, err := s.CopyBeside(context.Background(), folder, dir, repos)
	if slices.Sort(left); err != nil || !slices.Equal(left, []string{"data", "tools"}) {
		t.Fatalf("left out %v, %v", left, err)
	}
	for _, name := range []string{"AGENTS.md", "docs/guide/one.md", "services/Makefile"} {
		want, _ := os.ReadFile(filepath.Join(folder, name))
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != string(want) {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "web")); err == nil {
		t.Error("a repository was copied")
	}
	if to, err := os.Readlink(filepath.Join(dir, "CLAUDE.md")); err != nil || to != "AGENTS.md" {
		t.Errorf("CLAUDE.md leads to %q, %v", to, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "large")); err != nil || fi.Size() != besideFileBytes+1 {
		t.Errorf("a link to what was left out leads nowhere: %v", err)
	}

	if files := s.BesideAtRisk(context.Background(), dir, folder, repos); files.Risky() {
		t.Fatalf("fresh copies at risk: %+v", files)
	}
	writeFolderFile(t, dir, "docs/guide/one.md", "Two\n")
	writeFolderFile(t, dir, "plan.md", "Plan\n")
	if err := os.MkdirAll(filepath.Join(dir, "spike", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := s.BesideAtRisk(context.Background(), dir, folder, repos)
	if slices.Sort(files.Unsaved); files.Unknown || !slices.Equal(files.Unsaved, []string{"docs/", "plan.md", "spike/"}) {
		t.Fatalf("at risk = %+v", files)
	}
	// What is there already stays.
	if _, err := s.CopyBeside(context.Background(), folder, dir, repos); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "docs/guide/one.md")); string(got) != "Two\n" {
		t.Fatalf("a second copy wrote over %q", got)
	}
}
