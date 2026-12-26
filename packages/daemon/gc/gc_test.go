//go:build !js && !ios && !android

package gc

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path string, size int, at time.Time) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	touch(t, path, at)
	return path
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func gone(path string) bool {
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func entry(dir string, n int, kind string) string {
	hash := fmt.Sprintf("%02x%062x", n, n)
	return filepath.Join(dir, hash[:2], hash+kind)
}

func TestPruneCacheRemovesTheLeastRecentlyUsed(t *testing.T) {
	now, ctx := time.Now(), context.Background()
	const block = 4096
	dir := t.TempDir()
	// Ten entries of a block each, used 0 to 9 days ago.
	var entries []string
	for i := range 10 {
		entries = append(entries, write(t, entry(dir, i, "-d"), 100, now.Add(-time.Duration(i)*24*time.Hour)))
	}
	// Go keeps an executable in a directory.
	program := entry(dir, 200, "-d")
	write(t, filepath.Join(program, "tool"), block, now.Add(-20*24*time.Hour))
	touch(t, program, now.Add(-20*24*time.Hour))
	ancient := now.Add(-1000 * time.Hour)
	others := []string{
		write(t, filepath.Join(dir, "README"), 10, ancient),
		write(t, filepath.Join(dir, "trim.txt"), 10, ancient),
		write(t, filepath.Join(dir, "00", "notes-d"), 10, ancient),
		write(t, filepath.Join(dir, "fuzz", "case"), 10, ancient),
		write(t, filepath.Join(dir, "01", strings.Repeat("0", 64)+"-d"), 10, ancient),
	}

	if res, err := PruneCache(ctx, dir, 100*block, 0, now, false); err != nil || res.Files != 0 || res.Total != 11*block {
		t.Fatalf("a small cache: %+v, %v", res, err)
	}
	plan, err := PruneCache(ctx, dir, 8*block, 0, now, true)
	if err != nil || plan.Files != 3 || plan.Bytes != 3*block {
		t.Fatalf("dry run: %+v, %v", plan, err)
	}
	if gone(program) || gone(entries[9]) {
		t.Fatal("a dry run removed something")
	}
	if res, err := PruneCache(ctx, dir, 8*block, 0, now, false); err != nil || res != plan {
		t.Fatalf("removed %+v, %v; the dry run said %+v", res, err, plan)
	}
	if !gone(program) || !gone(entries[9]) || !gone(entries[8]) || gone(entries[7]) {
		t.Fatal("not the least recently used entries went")
	}
	// A low disk takes more than the limit asks for.
	if res, err := PruneCache(ctx, dir, 100*block, 2*block, now, false); err != nil || res.Files != 2 || !gone(entries[6]) || gone(entries[5]) {
		t.Fatalf("low disk: %+v, %v", res, err)
	}
	// What a build may be using stays, however little is allowed.
	if res, err := PruneCache(ctx, dir, 0, 1<<40, now, false); err != nil || res.Files != 5 || res.Short == 0 || gone(entries[0]) {
		t.Fatalf("everything: %+v, %v", res, err)
	}
	for _, path := range others {
		if gone(path) {
			t.Errorf("%s is no cache entry and is gone", path)
		}
	}
}

func TestPruneCacheDoesNotFollowLinks(t *testing.T) {
	now := time.Now()
	dir, outside := t.TempDir(), t.TempDir()
	file := write(t, entry(outside, 1, "-d"), 10, now.Add(-100*time.Hour))
	if err := os.Symlink(filepath.Dir(file), filepath.Join(dir, "01")); err != nil {
		t.Skip(err)
	}
	if res, err := PruneCache(context.Background(), dir, 0, 1<<40, now, false); err != nil || res.Files != 0 || gone(file) {
		t.Fatalf("followed a link: %+v, %v", res, err)
	}
}

func TestPruneTemp(t *testing.T) {
	now := time.Now()
	old := now.Add(-48 * time.Hour)
	tmp, builds := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("GOTMPDIR", "")
	dir := func(root, name string, inner time.Time) string {
		path := filepath.Join(root, name)
		write(t, filepath.Join(path, "b001", "file"), 5000, inner)
		touch(t, filepath.Join(path, "b001"), old)
		touch(t, path, old)
		return path
	}
	want := []string{
		dir(tmp, "go-build123456", old),
		dir(tmp, "kaji-snapshot-1", old),
		write(t, filepath.Join(tmp, "kaji-task-1.patch"), 10, old),
		dir(builds, ".package-daemon-1", old),
		write(t, filepath.Join(builds, "downloads", "v0.1.0.1", "download-1"), 10, old),
	}
	busy := dir(tmp, "go-build99", old)
	stays := []string{
		busy,
		dir(tmp, "go-build77", now),
		write(t, filepath.Join(tmp, "kaji-task-2.patch"), 10, now),
		// Files that a session, a worker or the user may still need.
		write(t, filepath.Join(tmp, "kaji-mcp-1.json"), 10, old),
		write(t, filepath.Join(tmp, "kaji-picture-1.png"), 10, old),
		dir(tmp, "kaji-agent-1", old),
		dir(tmp, "kaji-demo-1", old),
		dir(tmp, "kaji-prompt-1", old),
		dir(tmp, "go-build-notes", old),
		dir(tmp, "work", old),
		write(t, filepath.Join(builds, "selected.json"), 10, old),
	}
	inUse := func(string) ([]fs.FileInfo, error) {
		info, err := os.Stat(filepath.Join(busy, "b001", "file"))
		return []fs.FileInfo{info}, err
	}
	for _, dryRun := range []bool{true, false} {
		items, err := PruneTemp(context.Background(), TempPlaces(builds), 24*time.Hour, now, inUse, dryRun)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range items {
			got = append(got, it.Path)
			if it.Bytes == 0 {
				t.Errorf("%s has no size", it.Path)
			}
			if gone(it.Path) == dryRun {
				t.Errorf("dry run %v: %s", dryRun, it.Path)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("dry run %v: got %v, want %v", dryRun, got, want)
		}
	}
	for _, path := range stays {
		if gone(path) {
			t.Errorf("%s is gone", path)
		}
	}
}
