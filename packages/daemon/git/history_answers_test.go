//go:build !js

package git

import (
	"path/filepath"
	"testing"
)

// TestMissingHistoryIsAskedForAgain asks about commits that arrive only later. What git could not know then must not stay the answer.
func TestMissingHistoryIsAskedForAgain(t *testing.T) {
	r := newTestRepo(t)
	root := r.git("rev-parse", "HEAD")
	r.git("branch", "old")
	r.write("b.txt", "b\n")
	r.commitAll("second")
	head := r.git("rev-parse", "HEAD")

	t.Run("shallow clone", func(t *testing.T) {
		clone := filepath.Join(r.root, "shallow")
		r.gitIn(r.root, "clone", "--depth", "1", "--no-single-branch", "file://"+r.dir, clone)
		r.gitIn(clone, "branch", "old", "origin/old")
		svc := NewService()
		if svc.IsAncestor(r.ctx, clone, root, head) {
			t.Fatal("the shallow clone already knows the history")
		}
		if point, err := svc.branchPoint(r.ctx, clone, "old"); err == nil {
			t.Fatalf("the shallow clone already knows the branch point %s", point)
		}
		r.gitIn(clone, "fetch", "--unshallow")
		if !svc.IsAncestor(r.ctx, clone, root, head) {
			t.Error("the commit is still no ancestor after its history was fetched")
		}
		if point, err := svc.branchPoint(r.ctx, clone, "old"); err != nil || point != root {
			t.Errorf("branch point = %q, %v after its history was fetched", point, err)
		}
	})
	t.Run("commit fetched later", func(t *testing.T) {
		clone := filepath.Join(r.root, "clone")
		r.gitIn(r.root, "clone", r.dir, clone)
		r.write("c.txt", "c\n")
		r.commitAll("third")
		third := r.git("rev-parse", "HEAD")
		svc := NewService()
		if svc.IsAncestor(r.ctx, clone, head, third) {
			t.Fatal("the clone already knows the commit")
		}
		r.gitIn(clone, "fetch")
		if !svc.IsAncestor(r.ctx, clone, head, third) {
			t.Error("the commit is still no ancestor after it was fetched")
		}
	})
}
