//go:build !js

package cmdutil

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceRequestModes(t *testing.T) {
	req, err := WorkspaceRequest("--isolation", "--mode", "/repo", "", "worktree", "", "", "feat/x", "main", "", 0)
	if err != nil || !req.CreateWorktree || req.BranchName != "feat/x" || req.BaseBranch != "main" {
		t.Fatalf("branch-off: %+v %v", req, err)
	}
	req, err = WorkspaceRequest("--isolation", "--mode", "/repo", "", "worktree", "", "", "", "", "release", 0)
	if err != nil || req.BranchName != "release" || req.WorktreeAction != protocol.WorktreeActionCheckout {
		t.Fatalf("checkout-branch inferred: %+v %v", req, err)
	}
	req, err = WorkspaceRequest("--isolation", "--mode", "/repo", "", "worktree", "checkout-pr", "pr-slug", "", "", "", 42)
	if err != nil || req.PRNumber != 42 || req.CheckoutSource == nil || req.CheckoutSource.Number != 42 || req.WorktreeSlug != "pr-slug" {
		t.Fatalf("checkout-pr: %+v %v", req, err)
	}
	for _, bad := range []struct {
		isolation, mode, newBranch, base, branch string
		prNumber                                 int
		want                                     string
	}{
		{isolation: "local", newBranch: "x", want: "require --isolation worktree"},
		{isolation: "worktree", mode: "checkout-pr", want: "--mode checkout-pr requires --pr-number"},
		{isolation: "worktree", mode: "checkout-branch", want: "--mode checkout-branch requires --branch"},
		{isolation: "worktree", mode: "branch-off", newBranch: "x", prNumber: 7, want: "not used with --mode branch-off"},
		{isolation: "worktree", mode: "checkout-branch", branch: "x", newBranch: "y", want: "not used with --mode checkout-branch"},
		{isolation: "worktree", branch: "x", base: "main", want: "not used with --mode checkout-branch"},
		{isolation: "worktree", mode: "checkout-pr", prNumber: 7, branch: "x", want: "not used with --mode checkout-pr"},
		{isolation: "worktree", base: "main", prNumber: 7, want: "not used with --mode checkout-pr"},
		{isolation: "worktree", mode: "bogus", want: `unsupported --mode "bogus"`},
		{isolation: "sandbox", want: `unsupported workspace kind "sandbox"`},
	} {
		if _, err := WorkspaceRequest("--isolation", "--mode", "/repo", "", bad.isolation, bad.mode, "", bad.newBranch, bad.base, bad.branch, bad.prNumber); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("%+v: got %v", bad, err)
		}
	}
}

func TestDeepestWorkspaceFor(t *testing.T) {
	repo := filepath.FromSlash("/src/app")
	wt := filepath.FromSlash("/src/app/.worktrees/feat")
	list := []protocol.Workspace{{ID: "repo", Cwd: repo}, {ID: "wt", Cwd: wt}, {ID: "sibling", Cwd: filepath.FromSlash("/src/application")}}
	if ws, ok := deepestWorkspaceFor(list, filepath.Join(wt, "pkg")); !ok || ws.ID != "wt" {
		t.Fatalf("worktree subdir: %+v %v", ws, ok)
	}
	if ws, ok := deepestWorkspaceFor(list, repo); !ok || ws.ID != "repo" {
		t.Fatalf("repo root: %+v %v", ws, ok)
	}
	if _, ok := deepestWorkspaceFor(list, filepath.FromSlash("/elsewhere")); ok {
		t.Fatal("unrelated directory matched")
	}
}

func TestWorkingDirOnHost(t *testing.T) {
	FlagOn = "box"
	defer func() { FlagOn = "" }()
	for _, dir := range []string{"/srv/app", `C:\src\app`, "c:/src/app", `\\nas\src`} {
		if got, err := WorkingDir(dir); err != nil || got != dir {
			t.Errorf("WorkingDir(%q) = %q %v", dir, got, err)
		}
	}
	for _, dir := range []string{"", ".", "app", "~/app", "C:app"} {
		if got, err := WorkingDir(dir); err == nil {
			t.Errorf("WorkingDir(%q) = %q", dir, got)
		}
	}
}
