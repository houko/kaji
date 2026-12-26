//go:build !js

package git

import (
	"slices"
	"testing"
)

func TestUnsavedWork(t *testing.T) {
	r := newRemoteRepo(t)
	check := func(name, dir string, want ...string) {
		t.Helper()
		got, err := r.svc.UnsavedWork(r.ctx, dir, r.dir)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q %v, want %q", name, got, err, want)
		}
	}
	check("a pushed checkout", r.dir)

	tree, _ := r.branchOff("feat", "main")
	check("a new worktree", tree)
	r.writeIn(tree, "a.txt", "a\n")
	check("an untracked file", tree, "uncommitted changes")
	check("the main checkout beside it", r.dir)
	r.gitIn(tree, "add", "-A")
	r.gitIn(tree, "commit", "-q", "-m", "a")
	check("a commit", tree, "commits on no remote")
	check("the branch of a worktree, seen from the main checkout", r.dir, "commits on no remote")
	r.gitIn(tree, "push", "-q", "origin", "feat")
	check("a pushed commit", tree)

	r.gitIn(tree, "checkout", "-q", "--detach")
	r.gitIn(tree, "commit", "-q", "--allow-empty", "-m", "on no branch")
	check("a commit on no branch", tree, "commits on no remote")
	check("the main checkout cannot see it", r.dir)

	r.writeIn(tree, "a.txt", "b\n")
	r.gitIn(tree, "stash", "-q")
	check("a stash", r.dir, "a stash")

	empty := t.TempDir()
	r.gitIn(empty, "init", "-q", "-b", "main")
	if got, err := r.svc.UnsavedWork(r.ctx, empty, empty); err != nil || len(got) != 0 {
		t.Errorf("an empty repository: %q %v", got, err)
	}
}
