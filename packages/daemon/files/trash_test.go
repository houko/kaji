//go:build !js && ((darwin && !ios) || (linux && !android))

package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
)

func TestTrashAndRestore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	root, other := t.TempDir(), t.TempDir()
	svc := NewService()
	keep := filepath.Join(root, "dir", "keep.txt")
	writeFile(t, keep, "x")
	for _, rel := range []string{"", ".", "dir/..", "missing.txt"} {
		if res, err := svc.Trash(root, rel); err == nil {
			t.Errorf("Trash(%q) = %+v", rel, res)
		}
	}
	res, err := svc.Trash(root, "dir")
	if err != nil || !res.Deleted || res.UndoID == "" || res.NoTrash != "" {
		t.Fatalf("trash = %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Dir(keep)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir after trash: %v", err)
	}
	if err := svc.RestoreTrashed(other, res.UndoID); err == nil {
		t.Fatal("another workspace took the entry back")
	}
	if err := svc.RestoreTrashed(root, res.UndoID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(keep); string(b) != "x" {
		t.Fatalf("restored file holds %q", b)
	}
	if err := svc.RestoreTrashed(root, res.UndoID); err == nil {
		t.Fatal("restored twice")
	}
}

func TestTrashKeepsWhatCannotGoThere(t *testing.T) {
	home := t.TempDir()
	// A file stands where the trash would be.
	writeFile(t, filepath.Join(home, ".Trash"), "")
	writeFile(t, filepath.Join(home, ".local"), "")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a")
	res, err := NewService().Trash(root, "a.txt")
	if err != nil || res.Deleted || res.NoTrash == "" || res.UndoID != "" {
		t.Fatalf("trash = %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatalf("the file is gone: %v", err)
	}
}

func TestTrashRefusesOwnDatabase(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".kaji")
	writeFile(t, filepath.Join(home, "config.yaml"), "")
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := NewService().Trash(root, ".kaji/kaji.db"); !errors.Is(err, store.ErrOwnFile) {
		t.Fatalf("own database = %v", err)
	}
}
