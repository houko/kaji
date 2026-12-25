//go:build !js

package server_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startOpsDaemon(t *testing.T) (*client.Client, context.Context) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("daemon start failed: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("client connect failed: %v", err)
	}
	t.Cleanup(func() { cl.Close() })
	return cl, ctx
}

func TestSessionReloadAndDetachRPC(t *testing.T) {
	cl, ctx := startOpsDaemon(t)
	cwd := t.TempDir()
	parent, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Labels: map[string]string{"role": "worker"}}})
	if err != nil {
		t.Fatal(err)
	}

	det, err := cl.DetachSession(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if det.ID != child.ID || det.ParentSessionID != "" {
		t.Fatalf("detach response = %+v", det)
	}

	if _, err := cl.ArchiveSession(ctx, child.ID, true); err != nil {
		t.Fatal(err)
	}
	rel, err := cl.ReloadSession(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Session.ID != child.ID || rel.Session.Archived || rel.Session.Status != protocol.SessionStatusIdle {
		t.Fatalf("reload response = %+v", rel.Session)
	}

	upd, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: child.ID, Labels: map[string]string{"role": "lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Labels["role"] != "lead" {
		t.Fatalf("labels = %v", upd.Labels)
	}

	if _, err := cl.ReloadSession(ctx, "se-missing"); err == nil {
		t.Fatal("expected reload error for unknown session")
	}
}

func TestCreateWorkspaceChecksOutPullRequest(t *testing.T) {
	cl, ctx := startOpsDaemon(t)
	gitRun := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Kaji Test", "GIT_AUTHOR_EMAIL=test@kaji.dev",
			"GIT_COMMITTER_NAME=Kaji Test", "GIT_COMMITTER_EMAIL=test@kaji.dev",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	gitRun(root, "init", "--bare", "-b", "main", origin)
	repo := filepath.Join(root, "app")
	gitRun(root, "clone", origin, repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(repo, "add", ".")
	gitRun(repo, "commit", "-m", "initial")
	gitRun(repo, "push", "origin", "main")
	// Simulate a forge pull request head ref on the remote.
	gitRun(repo, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("pr\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(repo, "add", ".")
	gitRun(repo, "commit", "-m", "feature")
	prHead := gitRun(repo, "rev-parse", "HEAD")
	gitRun(repo, "push", "origin", "feature:refs/pull/7/head")
	gitRun(repo, "checkout", "main")
	gitRun(repo, "branch", "-D", "feature")

	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		CreateWorktree: true,
		PRNumber:       7,
		WorktreeSlug:   "Review PR 7",
	})
	if err != nil {
		t.Fatal(err)
	}
	ws := resp.Workspace
	if ws.Branch != "pr-7" {
		t.Fatalf("branch = %q, want pr-7", ws.Branch)
	}
	if filepath.Base(ws.Cwd) != "app-wt-review-pr-7" {
		t.Fatalf("worktree dir = %q", ws.Cwd)
	}
	if got := gitRun(ws.Cwd, "rev-parse", "HEAD"); got != prHead {
		t.Fatalf("worktree HEAD = %s, want PR head %s", got, prHead)
	}
	// Nothing says whose head it is, so its setup waits for trust.
	if ws.UntrustedSource == nil || ws.UntrustedSource.Number != 7 {
		t.Fatalf("untrusted source = %+v", ws.UntrustedSource)
	}
	gitRun(ws.Cwd, "commit", "--allow-empty", "-m", "mine")
	mine := gitRun(ws.Cwd, "rev-parse", "HEAD")
	if _, err := cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: repo, Name: "pr-7"}); err != nil {
		t.Fatal(err)
	}
	again, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, PRNumber: 7})
	if err != nil || again.Workspace.Branch != "pr-7-1" {
		t.Fatalf("second checkout = %+v, %v", again.Workspace, err)
	}
	if got := gitRun(repo, "rev-parse", "pr-7"); got != mine {
		t.Fatalf("pr-7 was moved to %s, want %s", got, mine)
	}
}
