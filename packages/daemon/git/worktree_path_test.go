//go:build !js

package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorktreeRoot(t *testing.T) {
	r := newTestRepo(t)
	if got, want := r.svc.WorktreeDir(r.dir, "feat/one"), filepath.Join(r.root, "repo-wt-feat-one"); got != want {
		t.Fatalf("without a folder the worktree goes to %s, want %s", got, want)
	}
	root := filepath.Join(r.root, "disk", "worktrees")
	r.svc.WorktreeRoot = func() string { return root }

	branchOff, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/one", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "repo-wt-feat-one"); branchOff != want {
		t.Fatalf("the worktree is in %s, want %s", branchOff, want)
	}
	// Another repository of the same name with the same branch gets a folder of its own.
	if got, want := r.svc.WorktreeDir(filepath.Join(r.root, "elsewhere", "repo"), "feat/one"), branchOff+"-2"; got != want {
		t.Fatalf("a taken name gives %s, want %s", got, want)
	}

	r.git("branch", "feat/two")
	checkout, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: r.dir, Action: protocol.WorktreeActionCheckout, RefName: "feat/two"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "repo-wt-feat-two"); checkout.Path != want {
		t.Fatalf("the checked out branch is in %s, want %s", checkout.Path, want)
	}

	named := filepath.Join(r.root, "named")
	if got, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/three", "main", named); err != nil || got != named {
		t.Fatalf("a named folder was not kept: %s, %v", got, err)
	}
	if err := r.svc.RemoveWorktree(r.ctx, r.dir, branchOff, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(branchOff); !os.IsNotExist(err) {
		t.Fatalf("the removed worktree is still there: %v", err)
	}
}
