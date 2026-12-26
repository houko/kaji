//go:build linux && !android

package trash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfoFile(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	path := filepath.Join(t.TempDir(), "50% of it.txt")
	put(t, path, "x")
	item, err := Move(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(data, "Trash", "files", "50% of it.txt"); item.Path != want {
		t.Fatalf("path = %q, want %q", item.Path, want)
	}
	b, err := os.ReadFile(filepath.Join(data, "Trash", "info", "50% of it.txt.trashinfo"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.HasPrefix(s, "[Trash Info]\nPath=") || !strings.Contains(s, "/50%25%20of%20it.txt\nDeletionDate=") {
		t.Fatalf("info = %q", s)
	}
}

func TestTopOf(t *testing.T) {
	if top, err := topOf("/proc/self"); err != nil || top != "/proc" {
		t.Fatalf("top of /proc/self = %q %v", top, err)
	}
}
