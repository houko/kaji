//go:build !js

package files

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteRefusesRootAndMissingEntry(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	keep := filepath.Join(root, "dir", "keep.txt")
	writeFile(t, keep, "x")
	for _, rel := range []string{"", ".", "dir/..", "missing.txt"} {
		if err := svc.Delete(root, rel); err == nil {
			t.Errorf("Delete(%q) succeeded", rel)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a refused delete removed files: %v", err)
	}
	if err := svc.Delete(root, "dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(keep)); !os.IsNotExist(err) {
		t.Fatalf("dir after delete: %v", err)
	}
}

func TestRenameNeverReplaces(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	writeFile(t, filepath.Join(root, "b.txt"), "b")
	for _, pair := range [][2]string{{"a.txt", "b.txt"}, {"missing.txt", "c.txt"}, {"a.txt", "."}, {".", "c"}} {
		if err := svc.Rename(root, pair[0], pair[1]); err == nil {
			t.Errorf("Rename(%q, %q) succeeded", pair[0], pair[1])
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(b) != "b" {
		t.Fatalf("b.txt was replaced with %q", b)
	}
	// A change of case alone is a rename on every file system.
	if err := svc.Rename(root, "a.txt", "A.txt"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 || entries[0].Name() != "A.txt" {
		t.Fatalf("entries = %v %v", entries, err)
	}
}

func TestDeleteAndRenameActOnTheLink(t *testing.T) {
	root, shared := t.TempDir(), t.TempDir()
	svc := NewService()
	kept := filepath.Join(shared, "kept.txt")
	writeFile(t, kept, "x")
	link := filepath.Join(root, "node_modules")
	if err := os.Symlink(shared, link); err != nil {
		t.Skip(err)
	}
	if err := svc.Rename(root, "node_modules", "deps"); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(root, "deps")); err != nil || target != shared {
		t.Fatalf("renamed link = %q %v", target, err)
	}
	writeFile(t, filepath.Join(root, "dir", "a.txt"), "a")
	if err := os.Symlink(shared, filepath.Join(root, "dir", "inner")); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"deps", "dir"} {
		if err := svc.Delete(root, rel); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s after delete: %v", rel, err)
		}
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("deleting a link reached what it points to: %v", err)
	}
}

func TestAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	inside := filepath.Join(root, "sub", "a.txt")
	if err := svc.WriteBytes(root, inside, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(inside); err != nil || string(b) != "a" {
		t.Fatalf("%s = %q %v", inside, b, err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := svc.Read(root, filepath.Join(real, "sub", "a.txt")); err != nil || res.Content != "a" {
		t.Fatalf("read by the resolved path = %+v %v", res, err)
	}
	outside := filepath.Join(t.TempDir(), "abs.txt")
	if err := svc.WriteBytes(root, outside, []byte("b")); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Fatalf("absolute path outside: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 1 {
		t.Fatalf("a refused write left %v", entries)
	}
}

func TestSuggestDirectoriesLimit(t *testing.T) {
	root := t.TempDir()
	for i := range 60 {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for limit, want := range map[int]int{0: 20, 30: 30, 60: 50} {
		if got := len(NewService().SuggestDirectories(root, "d", limit)); got != want {
			t.Errorf("limit %d gave %d folders, want %d", limit, got, want)
		}
	}
}
