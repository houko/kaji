//go:build !js

package git

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func diffPaths(files []protocol.CheckoutDiffFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Status+":"+f.Path)
	}
	sort.Strings(out)
	return out
}

func TestPinSnapshotCapturesUntrackedAndLeavesIndexAlone(t *testing.T) {
	r := newTestRepo(t)
	r.write(".gitignore", "ignored.log\n")
	r.commitAll("ignore logs")
	r.write("app.txt", "one\ntwo\nthree\nfour\n")
	r.write("staged.txt", "staged\n")
	r.git("add", "staged.txt")
	r.write("untracked.txt", "fresh\n")
	r.write("ignored.log", "noise\n")
	statusBefore := r.git("status", "--porcelain")

	sha, err := PinSnapshot(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.git("rev-parse", "refs/kaji/checkpoints/a1/t1/start"); got != sha {
		t.Fatalf("ref points at %s, want %s", got, sha)
	}
	if got := r.git("show", sha+":untracked.txt"); got != "fresh" {
		t.Fatalf("untracked file in snapshot = %q", got)
	}
	if got := r.git("show", sha+":app.txt"); got != "one\ntwo\nthree\nfour" {
		t.Fatalf("modified file in snapshot = %q", got)
	}
	if _, err := runGit(r.ctx, r.dir, "cat-file", "-e", sha+":ignored.log"); err == nil {
		t.Fatal("snapshot holds a .gitignore'd file")
	}
	if got := r.git("status", "--porcelain"); got != statusBefore {
		t.Fatalf("snapshot changed the checkout's status:\n%s\nwant\n%s", got, statusBefore)
	}
	// A gc keeps the pinned snapshot.
	r.git("gc", "--prune=now", "--quiet")
	if !objectExists(r.ctx, r.dir, sha) {
		t.Fatal("gc pruned a pinned checkpoint")
	}

	if err := DeleteRefs(r.ctx, r.dir, "refs/kaji/checkpoints/a1/"); err != nil {
		t.Fatal(err)
	}
	if out := r.git("for-each-ref", "refs/kaji/"); out != "" {
		t.Fatalf("refs left after delete: %s", out)
	}
}

func TestTurnDiffShowsOnlyTheTurnsChanges(t *testing.T) {
	r := newTestRepo(t)
	// Uncommitted work from before the turn stays out of the turn's diff.
	r.write("before.txt", "earlier work\n")
	start, err := PinSnapshot(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	r.write("app.txt", "one\nTWO\nthree\n")
	r.write("pkg/new.go", "package pkg\n")
	if err := os.Remove(filepath.Join(r.dir, "before.txt")); err != nil {
		t.Fatal(err)
	}

	// While the turn runs, the turn compares with the working tree.
	live, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeTurn, FromRef: start})
	if err != nil || live.Error != nil {
		t.Fatalf("live turn diff: %v %v", err, live.Error)
	}
	want := []string{"added:pkg/new.go", "deleted:before.txt", "modified:app.txt"}
	if got := diffPaths(live.Files); !slices.Equal(got, want) {
		t.Fatalf("live turn files = %v, want %v", got, want)
	}

	end, err := PinSnapshot(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/end")
	if err != nil {
		t.Fatal(err)
	}
	// Later edits are not part of the finished turn.
	r.write("after.txt", "later\n")
	done, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeTurn, FromRef: start, ToRef: end})
	if err != nil || done.Error != nil {
		t.Fatalf("turn diff: %v %v", err, done.Error)
	}
	if got := diffPaths(done.Files); !slices.Equal(got, want) {
		t.Fatalf("turn files = %v, want %v", got, want)
	}
	for _, f := range done.Files {
		if f.Path == "app.txt" && (f.OldContent != "one\ntwo\nthree\n" || f.NewContent != "one\nTWO\nthree\n" || f.Additions != 1 || f.Deletions != 1) {
			t.Fatalf("app.txt diff = %+v", f)
		}
	}

	st, err := TurnDiffStat(r.ctx, r.dir, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 3 || st.Additions != 2 || st.Deletions != 2 {
		t.Fatalf("stat = %+v, want 3 files +2 -2", st)
	}
}

func TestTurnDiffReportsMissingCheckpoint(t *testing.T) {
	r := newTestRepo(t)
	resp, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{Mode: protocol.DiffModeTurn, FromRef: "0123456789abcdef0123456789abcdef01234567"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != protocol.CheckoutErrCheckpointMissing {
		t.Fatalf("error = %+v, want %s", resp.Error, protocol.CheckoutErrCheckpointMissing)
	}
	if len(resp.Files) != 0 {
		t.Fatalf("files = %v, want none", resp.Files)
	}
}

func TestSnapshotTreeSeesSameSizeEditInTheIndexsSecond(t *testing.T) {
	r := newTestRepo(t)
	// Compare only mtime seconds and size, as git builds without nanosecond stat support do, so the racy-git case is deterministic.
	r.git("config", "core.trustctime", "false")
	r.git("config", "core.checkStat", "minimal")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	file := filepath.Join(r.dir, "same.txt")
	r.write("same.txt", "aaaa\n")
	if err := os.Chtimes(file, at, at); err != nil {
		t.Fatal(err)
	}
	r.commitAll("same size")
	// The edit keeps the size and lands in the second the index was last written.
	r.write("same.txt", "bbbb\n")
	index := filepath.Join(r.dir, ".git", "index")
	for _, p := range []string{file, index} {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := SnapshotTree(r.ctx, r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.git("show", tree+":same.txt"); got != "bbbb" {
		t.Fatalf("snapshot same.txt = %q, want the edit", got)
	}
}

func TestApplyTaskConflictAndReplay(t *testing.T) {
	r := newTestRepo(t)
	r.write("shared.txt", "base\n")
	r.commitAll("initial")
	pin := func(key string) string {
		t.Helper()
		id, err := PinSnapshot(r.ctx, r.dir, "refs/kaji/studio/test/"+key)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	base := pin("base")
	r.write("shared.txt", "worker\n")
	r.write("new.txt", "new\n")
	result := pin("result")
	if err := os.Remove(filepath.Join(r.dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	r.write("shared.txt", "local change\n")
	if err := ApplyTask(r.ctx, r.dir, base, result); err == nil {
		t.Fatal("overwrote conflict")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("partial patch")
	}
	r.write("shared.txt", "base\n")
	r.write("staged.txt", "keep\n")
	r.git("add", "staged.txt")
	index := r.git("write-tree")
	for range 2 {
		if err := ApplyTask(r.ctx, r.dir, base, result); err != nil {
			t.Fatal(err)
		}
		if r.git("write-tree") != index {
			t.Fatal("changed user index")
		}
		if data, err := os.ReadFile(filepath.Join(r.dir, "shared.txt")); err != nil || string(data) != "worker\n" {
			t.Fatal(string(data), err)
		}
	}
}

// A preview names what RestoreSnapshot writes, below the directory only, and counts what it leaves alone.
func TestRestorePreviewNamesWhatRestoringWrites(t *testing.T) {
	r := newTestRepo(t)
	r.write("sub/kept.txt", "same\n")
	r.write("sub/edited name.txt", "one\ntwo\n")
	r.write("sub/gone.txt", "gone\n")
	r.write("outside.txt", "old\n")
	sub := filepath.Join(r.dir, "sub")
	sha, err := PinCheckpoint(r.ctx, sub, "refs/kaji/checkpoints/a1/t1/start")
	if err != nil {
		t.Fatal(err)
	}
	r.write("sub/edited name.txt", "one\nthree\nfour\n")
	r.write("sub/created.txt", "new\n")
	r.write("outside.txt", "new\n")
	if err := os.Remove(filepath.Join(sub, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	before := r.git("status", "--porcelain")

	preview, ok, err := RestorePreview(r.ctx, sub, sha)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	want := []protocol.RewindFile{{Path: "edited name.txt", Additions: 1, Deletions: 2}, {Path: "gone.txt", Additions: 1, Restored: true}}
	if !slices.Equal(preview.Files, want) || preview.FileCount != 2 || preview.Kept != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	if got := r.git("status", "--porcelain"); got != before || r.read("sub/edited name.txt") != "one\nthree\nfour\n" {
		t.Fatalf("a preview changed the checkout:\n%s", got)
	}

	if err := RestoreSnapshot(r.ctx, sub, sha); err != nil {
		t.Fatal(err)
	}
	if preview, _, err = RestorePreview(r.ctx, sub, sha); err != nil || preview.FileCount != 0 || preview.Kept != 1 {
		t.Fatalf("after restoring, preview = %+v, err=%v", preview, err)
	}
	if _, ok, err := RestorePreview(r.ctx, sub, "1111111111111111111111111111111111111111"); ok || err != nil {
		t.Fatalf("a checkpoint git no longer holds: ok=%v err=%v", ok, err)
	}
}
