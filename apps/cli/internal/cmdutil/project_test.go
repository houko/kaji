//go:build !js

package cmdutil

import (
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceRequestModes(t *testing.T) {
	req, err := WorkspaceRequest("/repo", "", "worktree", "", "", "feat/x", "main", "", 0)
	if err != nil || !req.CreateWorktree || req.BranchName != "feat/x" || req.BaseBranch != "main" {
		t.Fatalf("branch-off: %+v %v", req, err)
	}
	req, err = WorkspaceRequest("/repo", "", "worktree", "", "", "", "", "release", 0)
	if err != nil || req.BranchName != "release" || req.WorktreeAction != protocol.WorktreeActionCheckout {
		t.Fatalf("checkout-branch inferred: %+v %v", req, err)
	}
	req, err = WorkspaceRequest("/repo", "", "worktree", "checkout-pr", "pr-slug", "", "", "", 42)
	if err != nil || req.PRNumber != 42 || req.CheckoutSource == nil || req.CheckoutSource.Number != 42 || req.WorktreeSlug != "pr-slug" {
		t.Fatalf("checkout-pr: %+v %v", req, err)
	}
	for _, bad := range [][]string{
		{"local", "", "x"},              // worktree options without worktree isolation
		{"worktree", "checkout-pr", ""}, // missing PR number
		{"worktree", "checkout-branch", ""},
		{"sandbox", "", ""},
	} {
		if _, err := WorkspaceRequest("/repo", "", bad[0], bad[1], "", bad[2], "", "", 0); err == nil {
			t.Fatalf("expected error for %v", bad)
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
