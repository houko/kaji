//go:build !js

package files

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVersionClassifiesFiles(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "main.go"), "package main\n")
	writeFile(t, filepath.Join(root, "logo.png"), "\x89PNG\r\n\x1a\n\x00\x00")
	writeFile(t, filepath.Join(root, "blob.bin"), "a\x00b")

	v := svc.Version(root, "main.go")
	if v.Status != protocol.FileVersionReady || v.Kind != protocol.FileKindText || v.Revision == "" || v.Size != 13 || v.ModifiedAt == "" {
		t.Fatalf("text version = %+v", v)
	}
	if v := svc.Version(root, "logo.png"); v.Kind != protocol.FileKindImage || v.MimeType != "image/png" {
		t.Fatalf("image version = %+v", v)
	}
	if v := svc.Version(root, "blob.bin"); v.Kind != protocol.FileKindBinary {
		t.Fatalf("binary version = %+v", v)
	}
	if v := svc.Version(root, "missing.txt"); v.Status != protocol.FileVersionMissing {
		t.Fatalf("missing version = %+v", v)
	}
	if v := svc.Version(root, "../escape"); v.Status != protocol.FileVersionError {
		t.Fatalf("escape version = %+v", v)
	}

	read, err := svc.Read(root, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if read.Revision != svc.Version(root, "main.go").Revision || read.Kind != protocol.FileKindText {
		t.Fatalf("Read revision %q does not match Version", read.Revision)
	}
}

func TestRevisionChangesOnSameSizeRewrite(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	p := filepath.Join(root, "a.txt")
	writeFile(t, p, "aaaa")
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	_ = os.Chtimes(p, mt, mt)
	before := svc.Version(root, "a.txt").Revision
	writeFile(t, p, "bbbb")
	_ = os.Chtimes(p, mt, mt)
	if after := svc.Version(root, "a.txt").Revision; after == before {
		t.Fatalf("revision unchanged after same-size, same-mtime rewrite: %q", after)
	}
}

func TestSaveDetectsConflicts(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	p := filepath.Join(root, "src", "app.go")
	writeFile(t, p, "v1\n")
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	rev := svc.Version(root, "src/app.go").Revision

	res := svc.Save(root, "src/app.go", "v2\n", rev)
	if res.Status != protocol.FileSaveWritten || res.Version.Revision == "" || res.Version.Revision == rev {
		t.Fatalf("first save = %+v", res)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2\n" {
		t.Fatalf("content after save = %q", b)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode not preserved: %v", info.Mode())
	}

	// Saving with the stale revision is a conflict and leaves the file alone.
	res2 := svc.Save(root, "src/app.go", "stale\n", rev)
	if res2.Status != protocol.FileSaveConflict || res2.Version.Revision != res.Version.Revision {
		t.Fatalf("stale save = %+v", res2)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2\n" {
		t.Fatalf("stale save overwrote: %q", b)
	}

	// A deleted file reports a missing conflict; saving with an empty revision recreates it.
	_ = os.Remove(p)
	res3 := svc.Save(root, "src/app.go", "v3\n", res.Version.Revision)
	if res3.Status != protocol.FileSaveConflict || res3.Version.Status != protocol.FileVersionMissing {
		t.Fatalf("save after delete = %+v", res3)
	}
	if res4 := svc.Save(root, "src/app.go", "v3\n", ""); res4.Status != protocol.FileSaveWritten {
		t.Fatalf("recreate = %+v", res4)
	}

	// An empty revision against an existing file is a conflict, never a blind overwrite.
	if res5 := svc.Save(root, "src/app.go", "blind\n", ""); res5.Status != protocol.FileSaveConflict {
		t.Fatalf("blind save = %+v", res5)
	}
	if res6 := svc.Save(root, "../x", "x", ""); res6.Status != protocol.FileSaveError {
		t.Fatalf("escape save = %+v", res6)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "src"))
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestCreateAndDuplicateEntries(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	dir, err := svc.CreateEntry(root, "", "pkg", "directory")
	if err != nil || dir != "pkg" {
		t.Fatalf("create dir = %q, %v", dir, err)
	}
	f, err := svc.CreateEntry(root, "pkg", "util.go", "file")
	if err != nil || f != "pkg/util.go" {
		t.Fatalf("create file = %q, %v", f, err)
	}
	if _, err := svc.CreateEntry(root, "pkg", "util.go", "file"); err == nil {
		t.Fatal("creating an existing file succeeded")
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if _, err := svc.CreateEntry(root, "", bad, "file"); err == nil {
			t.Fatalf("invalid name %q accepted", bad)
		}
	}
	if _, err := svc.CreateEntry(root, "pkg/util.go", "x", "file"); err == nil {
		t.Fatal("created inside a file")
	}

	writeFile(t, filepath.Join(root, "pkg", "util.go"), "package pkg\n")
	c1, err := svc.Duplicate(root, "pkg/util.go")
	if err != nil || c1 != "pkg/util copy.go" {
		t.Fatalf("duplicate file = %q, %v", c1, err)
	}
	c2, err := svc.Duplicate(root, "pkg/util.go")
	if err != nil || c2 != "pkg/util copy 2.go" {
		t.Fatalf("second duplicate = %q, %v", c2, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "pkg", "util copy.go")); string(b) != "package pkg\n" {
		t.Fatalf("copy content = %q", b)
	}
	d1, err := svc.Duplicate(root, "pkg")
	if err != nil || d1 != "pkg copy" {
		t.Fatalf("duplicate dir = %q, %v", d1, err)
	}
	if _, err := os.Stat(filepath.Join(root, "pkg copy", "util copy 2.go")); err != nil {
		t.Fatalf("directory copy incomplete: %v", err)
	}
	if _, err := svc.Duplicate(root, "."); err == nil {
		t.Fatal("duplicated the workspace root")
	}
}

func TestRenameNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	writeFile(t, filepath.Join(root, "a.go"), "a")
	writeFile(t, filepath.Join(root, "b.go"), "b")
	writeFile(t, filepath.Join(root, "docs", "one.md"), "one")
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	taken := []string{"b.go", "docs", "empty"}
	if err := os.Symlink("nowhere", filepath.Join(root, "dangling")); err == nil {
		taken = append(taken, "dangling")
	}
	// Another name of the same file is still a name in use: the system would report a rename that did nothing.
	if err := os.Link(filepath.Join(root, "a.go"), filepath.Join(root, "linked.go")); err == nil {
		taken = append(taken, "linked.go")
	}
	for _, to := range taken {
		if err := svc.Rename(root, "a.go", to); err == nil || err.Error() != fmt.Sprintf("%q already exists", to) {
			t.Fatalf("rename a.go to %s = %v", to, err)
		}
	}
	for _, to := range []string{"b.go", "empty"} {
		if err := svc.Rename(root, "docs", to); err == nil {
			t.Fatalf("renamed docs over %s", to)
		}
	}
	if read("a.go") != "a" || read("b.go") != "b" || read("docs/one.md") != "one" {
		t.Fatal("a refused rename changed a file")
	}
	for _, rel := range taken {
		if _, err := os.Lstat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("a refused rename removed %s: %v", rel, err)
		}
	}

	if err := svc.Rename(root, "a.go", "docs/c.go"); err != nil || read("docs/c.go") != "a" {
		t.Fatalf("rename to a free name = %v", err)
	}
	// Only the case changes, which a case-insensitive disk finds as an existing file.
	for _, r := range [][2]string{{"b.go", "B.go"}, {"docs", "Docs"}} {
		if err := svc.Rename(root, r[0], r[1]); err != nil {
			t.Fatalf("rename %s to %s = %v", r[0], r[1], err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	if !names["B.go"] || !names["Docs"] || names["b.go"] || names["docs"] {
		t.Fatalf("after changing case the folder holds %v", names)
	}
}

func TestSearchRanksMatches(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	writeFile(t, filepath.Join(root, "main.go"), "")
	writeFile(t, filepath.Join(root, "cmd", "server", "main.go"), "")
	writeFile(t, filepath.Join(root, "internal", "domain.go"), "")
	writeFile(t, filepath.Join(root, "node_modules", "main.go"), "")
	writeFile(t, filepath.Join(root, "docs", "maintenance.md"), "")

	got, err := svc.Search(root, "main.go", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 2 || got[0].Path != "main.go" || got[1].Path != "cmd/server/main.go" {
		t.Fatalf("ranking = %+v", got)
	}
	for _, e := range got {
		if e.Path == "node_modules/main.go" {
			t.Fatal("search descended into node_modules")
		}
	}
	fuzzy, _ := svc.Search(root, "mnt", 10)
	found := false
	for _, e := range fuzzy {
		if e.Path == "docs/maintenance.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("fuzzy search missed maintenance.md: %+v", fuzzy)
	}
	if empty, _ := svc.Search(root, "  ", 10); len(empty) != 0 {
		t.Fatalf("blank query returned %v", empty)
	}
}

type versionRecorder struct {
	mu sync.Mutex
	vs []protocol.FileVersion
}

func (r *versionRecorder) add(v protocol.FileVersion) {
	r.mu.Lock()
	r.vs = append(r.vs, v)
	r.mu.Unlock()
}

func (r *versionRecorder) waitFor(t *testing.T, pred func(protocol.FileVersion) bool) protocol.FileVersion {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, v := range r.vs {
			if pred(v) {
				r.mu.Unlock()
				return v
			}
		}
		r.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no matching file version in %+v", r.vs)
	return protocol.FileVersion{}
}

func TestObserverNotifiesOnChange(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	p := filepath.Join(root, "notes.md")
	writeFile(t, p, "one\n")
	writeFile(t, filepath.Join(root, "other.md"), "x\n")

	var rec versionRecorder
	initial, unsub, err := svc.Observer().Subscribe(root, "notes.md", rec.add)
	if err != nil {
		t.Fatal(err)
	}
	if initial.Status != protocol.FileVersionReady {
		t.Fatalf("initial = %+v", initial)
	}
	// A second subscriber shares the same observation.
	var rec2 versionRecorder
	_, unsub2, err := svc.Observer().Subscribe(root, "notes.md", rec2.add)
	if err != nil {
		t.Fatal(err)
	}
	if n := svc.Observer().Count(); n != 1 {
		t.Fatalf("observed files = %d, want 1", n)
	}

	writeFile(t, p, "two\n")
	changed := rec.waitFor(t, func(v protocol.FileVersion) bool {
		return v.Status == protocol.FileVersionReady && v.Revision != initial.Revision
	})
	rec2.waitFor(t, func(v protocol.FileVersion) bool { return v.Revision == changed.Revision })

	// Edits to a sibling never notify.
	rec.mu.Lock()
	before := len(rec.vs)
	rec.mu.Unlock()
	writeFile(t, filepath.Join(root, "other.md"), "y\n")
	time.Sleep(300 * time.Millisecond)
	rec.mu.Lock()
	after := len(rec.vs)
	rec.mu.Unlock()
	if after != before {
		t.Fatalf("sibling edit notified: %+v", rec.vs[before:])
	}

	_ = os.Remove(p)
	rec.waitFor(t, func(v protocol.FileVersion) bool { return v.Status == protocol.FileVersionMissing })

	unsub()
	unsub2()
	unsub2()
	if n := svc.Observer().Count(); n != 0 {
		t.Fatalf("observed files after unsubscribe = %d", n)
	}
}

func TestObserverPollsWhenDirectoryMissing(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	obs := svc.Observer()
	obs.pollInterval = 50 * time.Millisecond

	var rec versionRecorder
	initial, unsub, err := obs.Subscribe(root, "later/file.txt", rec.add)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	if initial.Status != protocol.FileVersionMissing {
		t.Fatalf("initial = %+v", initial)
	}
	writeFile(t, filepath.Join(root, "later", "file.txt"), "hi\n")
	rec.waitFor(t, func(v protocol.FileVersion) bool { return v.Status == protocol.FileVersionReady })

	// Once the directory exists the observation returns to native watching.
	writeFile(t, filepath.Join(root, "later", "file.txt"), "hello\n")
	rec.waitFor(t, func(v protocol.FileVersion) bool { return v.Status == protocol.FileVersionReady && v.Size == 6 })
	if _, _, err := obs.Subscribe(root, "../outside", rec.add); err == nil {
		t.Fatal("subscribed outside the workspace")
	}
}

func TestObserverLateSubscriberDoesNotSwallowChange(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	obs := svc.Observer()
	// A long debounce keeps the change's restat pending while the second subscriber joins with the newer version.
	obs.debounce = 400 * time.Millisecond
	p := filepath.Join(root, "notes.md")
	writeFile(t, p, "one\n")

	var rec versionRecorder
	initial, unsub, err := obs.Subscribe(root, "notes.md", rec.add)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	writeFile(t, p, "two two\n")
	late, unsub2, err := obs.Subscribe(root, "notes.md", func(protocol.FileVersion) {})
	if err != nil {
		t.Fatal(err)
	}
	defer unsub2()
	if late.Revision == initial.Revision {
		t.Fatal("late subscriber saw the old revision")
	}
	rec.waitFor(t, func(v protocol.FileVersion) bool { return v.Revision == late.Revision })
}

// TestWriteNeverShowsHalfAFile reads a file while it is written again and again. A write that empties the file first loses it when the disk is full or the daemon ends in between.
func TestWriteNeverShowsHalfAFile(t *testing.T) {
	root := t.TempDir()
	svc := NewService()
	defer svc.Close()
	path := filepath.Join(root, "big.txt")
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	if err := svc.WriteBytes(root, "big.txt", data); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for range 200 {
			if err := svc.WriteBytes(root, "big.txt", data); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o755 {
				t.Fatalf("mode = %v, %v", info.Mode(), err)
			}
			return
		default:
		}
		if got, err := os.ReadFile(path); err != nil || len(got) != len(data) {
			t.Fatalf("read %d of %d bytes, %v", len(got), len(data), err)
		}
	}
}
