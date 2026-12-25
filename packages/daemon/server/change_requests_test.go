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

// fakeGHForPRs serves PR #9 from a fork at forkDir with head commit headSHA. `gh pr view` reports the state stored in stateFile, so a test can merge the PR.
func fakeGHForPRs(t *testing.T, forkDir, stateFile, headSHA string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"repo view") echo '{"owner":{"login":"acme"},"name":"widgets"}' ;;
"pr view")
  state=$(cat "STATE_FILE")
  printf '{"number":9,"title":"Add dark mode tokens","state":"%s","url":"https://github.com/acme/widgets/pull/9","isDraft":false,"headRefName":"dark-tokens","headRefOid":"HEAD_SHA","baseRefName":"main","author":{"login":"contrib"},"statusCheckRollup":[]}\n' "$state"
  ;;
"api graphql")
  case "$*" in
  *isCrossRepository*)
    echo '{"data":{"repository":{"pullRequest":{"number":9,"baseRefName":"main","headRefName":"dark-tokens","isCrossRepository":true,"headRepositoryOwner":{"login":"contrib"},"headRepository":{"sshUrl":"","url":"FORK_DIR"}}}}}'
    ;;
  *headRefOid*)
    printf 'HTTP/2.0 200 OK\r\nX-RateLimit-Remaining: 4999\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"abc","reviewDecision":null,"statusCheckRollup":null,"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n'
    ;;
  *) echo "unsupported graphql" >&2; exit 1 ;;
  esac
  ;;
*) echo "unsupported: $*" >&2; exit 1 ;;
esac
`
	script = strings.ReplaceAll(script, "FORK_DIR", forkDir)
	script = strings.ReplaceAll(script, "STATE_FILE", stateFile)
	script = strings.ReplaceAll(script, "HEAD_SHA", headSHA)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@kaji.local", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@kaji.local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
}

func TestDaemonChangeRequestCheckoutGatePollerAndWatches(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	origin := filepath.Join(root, "origin.git")
	fork := filepath.Join(root, "contrib", "widgets.git")
	repo := filepath.Join(root, "repo")
	for _, d := range []string{seed, origin, fork} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, origin, "init", "--bare", "-b", "main")
	gitIn(t, fork, "init", "--bare", "-b", "main")
	gitIn(t, seed, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(seed, "README.md"), []byte("# demo\n"), 0o644)
	gitIn(t, seed, "add", ".")
	gitIn(t, seed, "commit", "-m", "initial")
	gitIn(t, seed, "push", origin, "main")
	gitIn(t, seed, "checkout", "-b", "dark-tokens")
	_ = os.WriteFile(filepath.Join(seed, "tokens.txt"), []byte("dark\n"), 0o644)
	gitIn(t, seed, "add", ".")
	gitIn(t, seed, "commit", "-m", "tokens")
	gitIn(t, seed, "push", fork, "dark-tokens")
	gitIn(t, seed, "push", origin, "dark-tokens:refs/pull/9/head")
	gitIn(t, root, "clone", origin, repo)

	stateFile := filepath.Join(root, "pr-state")
	if err := os.WriteFile(stateFile, []byte("OPEN"), 0o644); err != nil {
		t.Fatal(err)
	}
	headOut, err := exec.Command("git", "-C", seed, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	fakeGHForPRs(t, fork, stateFile, strings.TrimSpace(string(headOut)))

	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("auto_archive_on_merge: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", ChangeRequestPollInterval: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. Checking out a fork's PR creates an untrusted worktree workspace.
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "#9 Add dark mode tokens",
		CreateWorktree: true,
		WorktreeAction: protocol.WorktreeActionCheckout,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: 9},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws := resp.Workspace
	if ws.Kind != protocol.WorkspaceKindWorktree || ws.Branch != "contrib/dark-tokens" || ws.BaseBranch != "main" {
		t.Fatalf("workspace: %+v", ws)
	}
	if ws.UntrustedSource == nil || ws.UntrustedSource.HeadRepository != "contrib/widgets" {
		t.Fatalf("fork checkout must be untrusted: %+v", ws.UntrustedSource)
	}
	if _, err := os.Stat(filepath.Join(ws.Cwd, "tokens.txt")); err != nil {
		t.Fatalf("PR head not checked out: %v", err)
	}

	// 2. Scripts are blocked until the workspace is trusted.
	_, err = cl.StartScript(ctx, ws.ID, ws.Cwd, "dev")
	if err == nil || !strings.Contains(err.Error(), "blocked for PR #9 from contrib/widgets") {
		t.Fatalf("script start on untrusted workspace: %v", err)
	}
	trusted, err := cl.TrustWorkspace(ctx, ws.ID)
	if err != nil || trusted.UntrustedSource != nil {
		t.Fatalf("trust: %+v %v", trusted, err)
	}
	if _, err := cl.StartScript(ctx, ws.ID, ws.Cwd, "dev"); err != nil && strings.Contains(err.Error(), "blocked") {
		t.Fatalf("trusted workspace still blocked: %v", err)
	}

	// 2b. A fork checkout made without a workspace keeps its gate in the worktree: scripts by cwd are blocked, a workspace opened on it later is untrusted, and trusting that workspace clears the gate.
	bare, err := cl.CreateWorktreeWithOptions(ctx, protocol.WorktreeCreateRequest{
		RepoRoot:       repo,
		Action:         protocol.WorktreeActionCheckout,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: 9},
	})
	if err != nil || bare.UntrustedSource == nil {
		t.Fatalf("worktree checkout of fork PR: %+v %v", bare, err)
	}
	if _, err := cl.StartScript(ctx, "", bare.Path, "dev"); err == nil || !strings.Contains(err.Error(), "blocked for PR #9") {
		t.Fatalf("script start in bare fork worktree: %v", err)
	}
	opened, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: bare.Path})
	if err != nil {
		t.Fatal(err)
	}
	if opened.Workspace.UntrustedSource == nil || opened.Workspace.UntrustedSource.Number != 9 {
		t.Fatalf("workspace opened on fork worktree must be untrusted: %+v", opened.Workspace.UntrustedSource)
	}
	if trusted, err := cl.TrustWorkspace(ctx, opened.Workspace.ID); err != nil || trusted.UntrustedSource != nil {
		t.Fatalf("trust opened workspace: %+v %v", trusted, err)
	}
	if _, err := cl.StartScript(ctx, "", bare.Path, "dev"); err != nil && strings.Contains(err.Error(), "blocked") {
		t.Fatalf("trusted fork worktree still blocked: %v", err)
	}

	// 3. Sessions can watch the PR over the session API.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := cl.SubscribeChangeRequest(ctx, ag.ID, "https://github.com/acme/widgets/pull/9")
	if err != nil || !sub.Subscribed || sub.HeadSha != "abc" {
		t.Fatalf("subscribe: %+v %v", sub, err)
	}
	watches, err := cl.ListChangeRequestWatches(ctx, ag.ID)
	if err != nil || len(watches) != 1 || watches[0].Description != "acme/widgets #9" {
		t.Fatalf("watches: %+v %v", watches, err)
	}
	unsub, err := cl.UnsubscribeChangeRequest(ctx, ag.ID, "https://github.com/acme/widgets/pull/9")
	if err != nil || !unsub.Removed {
		t.Fatalf("unsubscribe: %+v %v", unsub, err)
	}

	// 4. The background poller sees the PR merge remotely and auto-archives the clean worktree workspace, whose local HEAD is the PR head.
	if err := os.WriteFile(stateFile, []byte("MERGED"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		var got *protocol.Workspace
		for i := range list {
			if list[i].ID == ws.ID {
				got = &list[i]
			}
		}
		if got != nil && got.Archived {
			// Archiving removes the worktree, so the merged PR is recorded on the workspace rather than in its checkout status.
			if got.AutoArchivedPRURL != "https://github.com/acme/widgets/pull/9" {
				t.Fatalf("archived workspace lacks merged PR URL: %q", got.AutoArchivedPRURL)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("workspace not auto-archived after merge: %+v", got)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 5. Worktree archive removes the directory, keeps the branch, and archives its workspace.
	resp2, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, CreateWorktree: true, BranchName: "feat/cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	arch, err := cl.ArchiveWorktree(ctx, protocol.WorktreeArchiveRequest{RepoRoot: repo, Name: "feat/cleanup"})
	if err != nil {
		t.Fatal(err)
	}
	if !arch.RemovedDirectory || len(arch.ArchivedWorkspaces) != 1 || arch.ArchivedWorkspaces[0] != resp2.Workspace.ID {
		t.Fatalf("archive: %+v", arch)
	}
	if _, err := os.Stat(resp2.Workspace.Cwd); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still exists: %v", err)
	}
}
