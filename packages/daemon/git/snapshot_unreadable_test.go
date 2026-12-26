//go:build !js && !windows

package git

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSnapshotLeavesOutWhatGitCannotAdd keeps checkpoints working beside files git cannot store: one of another user, as a database container leaves them, and a repository without a commit yet.
func TestSnapshotLeavesOutWhatGitCannotAdd(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	r := newTestRepo(t)
	r.write("locked.txt", "old\n")
	r.commitAll("locked")
	r.write("locked.txt", "changed\n")
	r.write("app.txt", "work\n")
	r.write("notes.txt", "new\n")
	r.write("data/private", "x")
	locked := filepath.Join(r.dir, "locked.txt")
	for _, path := range []string{locked, filepath.Join(r.dir, "data", "private")} {
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
	}
	r.write("nested/file", "x")
	r.gitIn(filepath.Join(r.dir, "nested"), "init")

	const ref = "refs/kaji/test"
	if _, err := PinSnapshot(r.ctx, r.dir, ref); err == nil {
		t.Error("a snapshot that is to be complete says nothing about the files it lacks")
	}
	if _, err := PinCheckpoint(r.ctx, r.dir, ref); err != nil {
		t.Fatalf("no checkpoint: %v", err)
	}
	r.write("app.txt", "broken\n")
	if err := os.Remove(filepath.Join(r.dir, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := RestoreSnapshot(r.ctx, r.dir, ref); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"app.txt": "work\n", "notes.txt": "new\n", "locked.txt": "changed\n"} {
		if got, err := os.ReadFile(filepath.Join(r.dir, name)); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(r.dir, "nested", "file")); err != nil {
		t.Error(err)
	}
}
