//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorktreesGoToTheChosenFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	h := newImportHost(t, ctx, githubtest.New(t), 5)
	repo := filepath.Join(home, "code", "shop")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "init", "--quiet", "-b", "main")
	gitT(t, repo, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "first")

	cfg, err := h.cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(home, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"worktrees", filepath.Join(blocked, "worktrees")} {
		cfg.Worktrees.Root = root
		if _, err := h.cl.SetDaemonConfig(ctx, cfg); err == nil || !strings.Contains(err.Error(), "worktrees") {
			t.Fatalf("the folder %s was accepted: %v", root, err)
		}
	}
	cfg.Worktrees.Root = "~/trees"
	if _, err := h.cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	trees := filepath.Join(home, "trees")
	if left, err := os.ReadDir(trees); err != nil || len(left) != 0 {
		t.Fatalf("the folder was not made, or the check left something in it: %v, %v", left, err)
	}

	got, err := h.cl.CreateWorktree(ctx, repo, "feat/cart", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(trees, "shop-wt-feat-cart"); got != want {
		t.Errorf("the worktree is in %s, want %s", got, want)
	}
	proj, err := h.cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	made, err := h.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, Kind: protocol.WorkspaceKindWorktree, WorktreeSlug: "review-7", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(trees, "shop-wt-review-7"); made.Workspace.Cwd != want {
		t.Errorf("the workspace is in %s, want %s", made.Workspace.Cwd, want)
	}
}
