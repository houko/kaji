package git

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A status the daemon runs in the background must not rewrite the index: rewriting it takes index.lock, and a commit the user starts at that moment fails with "Unable to create index.lock".
func TestStatusLeavesTheIndexAlone(t *testing.T) {
	r := newTestRepo(t)
	index := filepath.Join(r.dir, ".git", "index")
	// The file's stat no longer matches the index entry, so a status with optional locks would refresh the entry and write the index back.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(r.dir, "app.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	r.git("status", "--porcelain")
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("status rewrote the index, taking index.lock")
	}
}

// A commit that starts while another git process briefly holds index.lock, as a diff refreshing the index does, goes through once the lock is released.
func TestCommitWaitsOutABriefIndexLock(t *testing.T) {
	r := newTestRepo(t)
	r.write("app.txt", "one\ntwo\nthree\nfour\n")
	r.git("add", "app.txt")
	lock := filepath.Join(r.dir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(250 * time.Millisecond)
		_ = os.Remove(lock)
	}()
	if _, err := runGit(context.Background(), r.dir, "commit", "-m", "add four"); err != nil {
		t.Fatalf("commit failed while the lock was held briefly: %v", err)
	}
	if got := r.git("log", "-1", "--format=%s"); got != "add four\n" && got != "add four" {
		t.Fatalf("last commit = %q", got)
	}
}

// A lock left behind by a crashed git still fails the command instead of hanging.
func TestCommitFailsOnAStaleIndexLock(t *testing.T) {
	r := newTestRepo(t)
	r.write("app.txt", "changed\n")
	r.git("add", "app.txt")
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "index.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := runGit(context.Background(), r.dir, "commit", "-m", "never"); err == nil {
		t.Fatal("commit succeeded with a stale index.lock")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("commit took %v to give up on a stale lock", d)
	}
}
