//go:build darwin && !ios

package trash

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// The system's own trash holds the file only for a moment.
func TestMoveWithTheSystem(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", u.HomeDir)
	path := filepath.Join(t.TempDir(), "kaji trash test é.txt")
	put(t, path, "x")
	item, err := Move(path)
	if err != nil {
		t.Skipf("this account has no trash to test with: %v", err)
	}
	t.Cleanup(func() {
		if item.Path != "" {
			_ = os.Remove(item.Path)
		}
	})
	if !gone(path) || item.Path == "" || item.Path == path {
		t.Fatalf("item = %+v", item)
	}
	if err := item.Restore(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "x" {
		t.Fatalf("restored %q", b)
	}
}
