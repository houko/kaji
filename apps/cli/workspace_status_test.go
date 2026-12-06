//go:build !js

package main

import (
	"path/filepath"
	"testing"

	"github.com/yldm/kaji/packages/protocol"
)

func TestWorkspaceStatusRequest(t *testing.T) {
	req, err := workspaceStatusRequest(true, " testing the fix ", "in-review")
	if err != nil || req.Comment == nil || *req.Comment != "testing the fix" || req.BoardStatus == nil || *req.BoardStatus != protocol.BoardInReview {
		t.Fatalf("comment and status: %+v %v", req, err)
	}
	req, err = workspaceStatusRequest(true, "", "")
	if err != nil || req.Comment == nil || *req.Comment != "" || req.BoardStatus != nil {
		t.Fatalf("clearing the comment: %+v %v", req, err)
	}
	if _, err := workspaceStatusRequest(false, "", ""); err == nil {
		t.Fatal("empty patch accepted")
	}
	if _, err := workspaceStatusRequest(false, "", "someday"); err == nil {
		t.Fatal("unknown status accepted")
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
