//go:build !js

package files

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func add(t *testing.T, svc *Service, root, rel, content string) string {
	t.Helper()
	f, err := svc.AddFile(root, rel, int64(len(content)), false)
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	if _, err := f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	got, err := f.Finish()
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, got)); err != nil || string(data) != content {
		t.Fatalf("%s holds %q: %v", got, data, err)
	}
	return got
}

func TestAddFileTakesNothingAway(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "notes.txt"), "mine")
	writeFile(t, filepath.Join(root, "docs", "guide.md"), "mine")
	for _, c := range [][2]string{
		{"notes.txt", "notes (2).txt"}, {"notes.txt", "notes (3).txt"}, {"docs", "docs (2)"}, {"new/deep/a.txt", "new/deep/a.txt"},
		{"src.tar.gz", "src.tar.gz"}, {"src.tar.gz", "src (2).tar.gz"}, {".env", ".env"}, {".env", ".env (2)"}, {"v1.2/LICENSE", "v1.2/LICENSE"}, {"v1.2/LICENSE", "v1.2/LICENSE (2)"},
	} {
		if got := add(t, svc, root, c[0], "theirs"); got != c[1] {
			t.Fatalf("%s was added as %s, want %s", c[0], got, c[1])
		}
	}
	for _, name := range []string{"notes.txt", "docs/guide.md"} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != "mine" {
			t.Fatalf("%s now holds %q: %v", name, data, err)
		}
	}
	for _, want := range []string{"v1.3", "v1.3 (2)"} {
		if got, err := svc.AddFolder(root, "v1.3"); err != nil || got != want {
			t.Fatalf("the folder was added as %s, want %s: %v", got, want, err)
		}
	}
	if runtime.GOOS != "windows" {
		f, err := svc.AddFile(root, "run.sh", 0, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Finish(); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(filepath.Join(root, "run.sh")); err != nil || info.Mode()&0o100 == 0 {
			t.Fatalf("the script cannot be run: %v", err)
		}
	}
}

func TestAddFileStaysInTheWorkspace(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	svc := NewService()
	links := map[string]string{"away": outside, "inside": "docs", "dangling.txt": filepath.Join(outside, "made.txt")}
	if err := os.Mkdir(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, to := range links {
		if err := os.Symlink(to, filepath.Join(root, name)); err != nil {
			t.Skip(err)
		}
	}
	for _, rel := range []string{"../out.txt", "away/out.txt", "away/deep/out.txt", ".", ""} {
		if f, err := svc.AddFile(root, rel, 0, false); err == nil {
			f.Abort()
			t.Errorf("%q was added", rel)
		}
		if got, err := svc.AddFolder(root, rel); err == nil {
			t.Errorf("the folder %q was added as %s", rel, got)
		}
	}
	if got := add(t, svc, root, "dangling.txt", "x"); got != "dangling (2).txt" {
		t.Errorf("a link that leads nowhere was replaced by %s", got)
	}
	add(t, svc, root, "inside/a.txt", "x")
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("%d entries were made outside: %v", len(entries), err)
	}
}

func TestAddFileThatDoesNotArrive(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	if _, err := svc.AddFile(root, "huge.iso", protocol.MaxFileAddBytes+1, false); err == nil {
		t.Fatal("a file over the limit was started")
	}
	f, err := svc.AddFile(root, "cut.txt", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("only half")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("too much")); err == nil {
		t.Fatal("more than announced was written")
	}
	if _, err := f.Finish(); err == nil {
		t.Fatal("half a file counts as added")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("%d entries stay: %v", len(entries), err)
	}
}
