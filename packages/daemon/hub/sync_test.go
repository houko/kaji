package hub

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeTree writes files, given by slash-separated path, below a new directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func syncLocal(t *testing.T, src, dst string) (protocol.DirectorySyncResult, error) {
	t.Helper()
	return NewManager(nil).SyncDirectoryWithContext(context.Background(), protocol.DirectorySyncRequest{SourceDir: src, TargetDir: dst, DeleteExtra: true, Exclude: []string{"keepme"}})
}

func TestLocalSyncComparesContentAndKeepsWhatItLeavesOut(t *testing.T) {
	src := writeTree(t, map[string]string{"a": "A", "same": "s", "node_modules/new": "n"})
	dst := writeTree(t, map[string]string{"a": "B", "same": "s", "extra": "x", "sub/extra": "x", ".git": "gitdir: elsewhere", "node_modules/keep": "k", "keepme/x": "x"})
	res, err := syncLocal(t, src, dst)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "A", "same": "s", ".git": "gitdir: elsewhere", "node_modules/keep": "k", "keepme/x": "x"}
	if got := readTree(t, dst); !maps.Equal(got, want) {
		t.Errorf("target = %v, want %v", got, want)
	}
	slices.Sort(res.Deleted)
	if !slices.Equal(res.Updated, []string{"a"}) || !slices.Equal(res.Deleted, []string{"extra", "sub/extra"}) || res.Skipped != 1 {
		t.Errorf("result = %+v", res)
	}
}

func TestSyncDeletesNothingWithoutAReadableSource(t *testing.T) {
	files := map[string]string{"p1": "1", "p2": "2"}
	dst := writeTree(t, files)
	if _, err := syncLocal(t, filepath.Join(t.TempDir(), "typo"), dst); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing source: %v", err)
	}
	if _, err := syncLocal(t, "src", dst); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative source: %v", err)
	}
	if _, err := syncLocal(t, dst, filepath.Join(dst, "sub", "new")); err == nil || !strings.Contains(err.Error(), "contain each other") {
		t.Errorf("target inside the source: %v", err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		src := writeTree(t, map[string]string{"p1": "1", "locked/p2": "2"})
		locked := filepath.Join(src, "locked")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(locked, 0o755)
		if _, err := syncLocal(t, src, dst); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("unreadable source: %v", err)
		}
	}
	if got := readTree(t, dst); !maps.Equal(got, files) {
		t.Errorf("a refused sync changed the target: %v", got)
	}
}

func TestSyncWithLinks(t *testing.T) {
	src := writeTree(t, map[string]string{"real": "r"})
	outside := writeTree(t, map[string]string{"f": "outside"})
	if err := os.Symlink(outside, filepath.Join(src, "dir")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Join(outside, "f"), filepath.Join(src, "file")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "src")
	if err := os.Symlink(src, linked); err != nil {
		t.Fatal(err)
	}
	// The source is named by a link; what sync leaves out of it, the linked folder, stays in the target.
	dst := writeTree(t, map[string]string{"dir/mine": "m", "extra": "x"})
	if _, err := syncLocal(t, linked, dst); err != nil {
		t.Fatal(err)
	}
	if got, want := readTree(t, dst), map[string]string{"real": "r", "file": "outside", "dir/mine": "m"}; !maps.Equal(got, want) {
		t.Errorf("target = %v, want %v", got, want)
	}
	man, err := NewManager(nil).BuildManifest(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(man.LeftOut)
	if !man.Found || len(man.Files) != 1 || !slices.Equal(man.LeftOut, []string{"dir", "file"}) {
		t.Errorf("manifest for another host = %+v", man)
	}
}
