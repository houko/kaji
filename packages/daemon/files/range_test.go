//go:build !js

package files

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReadRange(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "clip.mp4"), "0123456789")
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		offset, length int64
		want           string
	}{{0, 4, "0123"}, {4, 3, "456"}, {8, 100, "89"}, {10, 5, ""}, {1 << 40, 5, ""}} {
		got, size, err := svc.ReadRange(root, "clip.mp4", c.offset, c.length)
		if err != nil || string(got) != c.want || size != 10 {
			t.Errorf("%d bytes from %d = %q of %d, %v; want %q of 10", c.length, c.offset, got, size, err, c.want)
		}
	}
	for _, c := range []struct {
		name, path     string
		offset, length int64
	}{
		{"before the start", "clip.mp4", -1, 4},
		{"no length", "clip.mp4", 0, 0},
		{"more than a download", "clip.mp4", 0, protocol.MaxFileDownloadBytes + 1},
		{"a folder", ".", 0, 4},
		{"outside by its path", "../secret.txt", 0, 4},
		{"outside by a link", "link.txt", 0, 4},
		{"missing", "gone.mp4", 0, 4},
	} {
		if got, _, err := svc.ReadRange(root, c.path, c.offset, c.length); err == nil {
			t.Errorf("%s: read %q", c.name, got)
		}
	}
}
