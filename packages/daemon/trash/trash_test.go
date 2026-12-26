//go:build (darwin && !ios) || (linux && !android)

package trash

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func TestMoveAndRestore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a", "50% of it.txt"), filepath.Join(dir, "b", "50% of it.txt")
	put(t, first, "first")
	put(t, second, "second")
	one, err := Move(first)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Move(second)
	if err != nil {
		t.Fatal(err)
	}
	if !gone(first) || !gone(second) || one.Path == two.Path {
		t.Fatalf("moved to %q and %q", one.Path, two.Path)
	}
	// Something new in the old place stays.
	put(t, first, "newer")
	if err := one.Restore(); err == nil {
		t.Fatal("restoring took the place of a newer file")
	}
	if b, _ := os.ReadFile(first); string(b) != "newer" {
		t.Fatalf("the newer file holds %q", b)
	}
	// The folder went away meanwhile.
	if err := os.Remove(filepath.Dir(second)); err != nil {
		t.Fatal(err)
	}
	if err := two.Restore(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(second); string(b) != "second" || !gone(two.Path) || two.info != "" && !gone(two.info) {
		t.Fatalf("restored %q, in the trash: %v", b, !gone(two.Path))
	}
	if err := two.Restore(); err == nil {
		t.Fatal("restored twice")
	}
}

func TestMoveTakesFoldersAndLinksThemselves(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	dir, shared := t.TempDir(), t.TempDir()
	put(t, filepath.Join(shared, "kept.txt"), "x")
	put(t, filepath.Join(dir, "docs", "guide.md"), "x")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(shared, link); err != nil {
		t.Fatal(err)
	}
	folder, err := Move(filepath.Join(dir, "docs"))
	if err != nil {
		t.Fatal(err)
	}
	if gone(filepath.Join(folder.Path, "guide.md")) {
		t.Fatal("the folder arrived without its file")
	}
	moved, err := Move(link)
	if err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(moved.Path); err != nil || to != shared || gone(filepath.Join(shared, "kept.txt")) {
		t.Fatalf("link in the trash leads to %q %v", to, err)
	}
	if _, err := Move(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing = %v", err)
	}
}
