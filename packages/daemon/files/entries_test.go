//go:build !js

package files

import (
	"os"
	"path/filepath"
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
