//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedCheckoutRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "app.txt", "one\n")
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-m", "initial")
	return dir
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Kaji Test", "GIT_AUTHOR_EMAIL=test@kaji.dev",
		"GIT_COMMITTER_NAME=Kaji Test", "GIT_COMMITTER_EMAIL=test@kaji.dev",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func startCheckoutDaemon(t *testing.T) (*Daemon, *client.Client, context.Context) {
	t.Helper()
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return d, cl, ctx
}

func TestCheckoutOpsRPCs(t *testing.T) {
	repo := seedCheckoutRepo(t)
	_, cl, ctx := startCheckoutDaemon(t)

	gitCmd(t, repo, "checkout", "-b", "feat/rpc")
	writeFile(t, repo, "app.txt", "feature\n")
	gitCmd(t, repo, "commit", "-am", "feat: change")

	// Merge to base succeeds and reports where it ran.
	res, err := cl.MergeToBase(ctx, protocol.MergeToBaseRequest{Cwd: repo, BaseRef: "main"})
	if err != nil || !res.Success || res.OperationCwd == "" {
		t.Fatalf("merge to base: %+v, %v", res, err)
	}

	// A conflicting merge from base surfaces a typed MERGE_CONFLICT error.
	gitCmd(t, repo, "checkout", "main")
	writeFile(t, repo, "app.txt", "main side\n")
	gitCmd(t, repo, "commit", "-am", "chore: main side")
	gitCmd(t, repo, "checkout", "feat/rpc")
	writeFile(t, repo, "app.txt", "feature side\n")
	gitCmd(t, repo, "commit", "-am", "feat: feature side")
	err = cl.MergeFromBase(ctx, protocol.MergeFromBaseRequest{Cwd: repo, BaseRef: "main"})
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrMergeConflict || len(ce.ConflictFiles) != 1 {
		t.Fatalf("merge from base conflict: %v", err)
	}

	// Rename and validate branch.
	if _, err := cl.RenameBranch(ctx, repo, "Not Valid"); !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrNotAllowed {
		t.Fatalf("invalid rename: %v", err)
	}
	if b, err := cl.RenameBranch(ctx, repo, "feat/renamed"); err != nil || b != "feat/renamed" {
		t.Fatalf("rename: %q %v", b, err)
	}
	if v, err := cl.ValidateBranch(ctx, repo, "feat/renamed"); err != nil || !v.Exists {
		t.Fatalf("validate: %+v %v", v, err)
	}

	// Commit diff and single-file commit diff.
	head := gitCmd(t, repo, "rev-parse", "HEAD")[:40]
	cd, err := cl.CommitDiff(ctx, repo, head)
	if err != nil || len(cd.Files) != 1 || cd.Files[0].Path != "app.txt" || cd.Patch == "" {
		t.Fatalf("commit diff: %+v %v", cd, err)
	}
	if _, err := cl.CommitFileDiff(ctx, repo, head, "", ""); err == nil {
		t.Fatal("file diff without path should fail")
	}

	// Diff with the new "all" mode and ignoreWhitespace option.
	writeFile(t, repo, "new.txt", "n\n")
	dr, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: repo, Mode: protocol.DiffModeAll, BaseRef: "main", IgnoreWhitespace: true})
	if err != nil || len(dr.Files) < 2 {
		t.Fatalf("all diff: %+v %v", dr, err)
	}

	// Workspace base branch must name an existing branch.
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetWorkspaceBaseBranch(ctx, ws.Workspace.ID, "does-not-exist"); err == nil {
		t.Fatal("unknown base branch accepted")
	}
	updated, err := cl.SetWorkspaceBaseBranch(ctx, ws.Workspace.ID, "main")
	if err != nil || updated.BaseBranch != "main" {
		t.Fatalf("set base branch: %+v %v", updated, err)
	}

	// Auto-merge validation runs before gh is invoked.
	if err := cl.SetPRAutoMerge(ctx, repo, 1, true, ""); err == nil {
		t.Fatal("enabling auto-merge without a method should fail")
	}
	if _, err := cl.CheckDetails(ctx, protocol.CheckDetailsRequest{Cwd: repo}); err == nil {
		t.Fatal("check details without an address should fail")
	}
}

func TestCheckoutDiffSubscriptionPushesUpdates(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)

	updates := make(chan protocol.CheckoutDiffResponse, 8)
	sub, err := cl.SubscribeCheckoutDiff(ctx, protocol.CheckoutDiffSubscribeRequest{Cwd: repo}, func(r protocol.CheckoutDiffResponse) { updates <- r })
	if err != nil {
		t.Fatal(err)
	}
	if sub.SubscriptionID == "" || len(sub.Diff.Files) != 0 {
		t.Fatalf("initial subscription = %+v", sub)
	}
	// Watches are installed in the background; edit only once they are live.
	waitForCanary(t, d.watcher, absRoot(repo))

	writeFile(t, repo, "app.txt", "one\ntwo\n")
	select {
	case r := <-updates:
		if len(r.Files) != 1 || r.Files[0].Path != "app.txt" {
			t.Fatalf("update = %+v", r.Files)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no diff update pushed after a file change")
	}

	// A client that only asks whether the diff changed hears of an edit that keeps the counts, without the files.
	changes := make(chan protocol.CheckoutDiffResponse, 8)
	quiet, err := cl.SubscribeCheckoutDiff(ctx, protocol.CheckoutDiffSubscribeRequest{Cwd: repo, ChangesOnly: true}, func(r protocol.CheckoutDiffResponse) { changes <- r })
	if err != nil || len(quiet.Diff.Files) != 0 {
		t.Fatalf("subscription to changes = %+v, %v", quiet, err)
	}
	writeFile(t, repo, "app.txt", "one\nTWO\n")
	select {
	case r := <-changes:
		if len(r.Files) != 0 {
			t.Fatalf("a subscription to changes was sent %+v", r.Files)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("an edit that keeps the counts was not announced")
	}
	select {
	case <-updates:
	case <-time.After(10 * time.Second):
		t.Fatal("no diff update pushed after the second change")
	}
	if err := cl.UnsubscribeCheckoutDiff(ctx, quiet.SubscriptionID); err != nil {
		t.Fatal(err)
	}

	// An explicit refresh with an unchanged diff pushes nothing.
	d.refreshCheckoutDiffs(absRoot(repo))
	select {
	case r := <-updates:
		t.Fatalf("unexpected duplicate update: %+v", r.Files)
	case <-time.After(300 * time.Millisecond):
	}

	if err := cl.UnsubscribeCheckoutDiff(ctx, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}
	d.diffSubs.mu.Lock()
	remaining := len(d.diffSubs.byID)
	d.diffSubs.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("subscription not removed: %d left", remaining)
	}
}

func TestArchiveWorkspaceScopeRemovesWorktree(t *testing.T) {
	repo := seedCheckoutRepo(t)
	_, cl, ctx := startCheckoutDaemon(t)

	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "wt", CreateWorktree: true, BranchName: "feat/archive-me", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	wtDir := resp.Workspace.Cwd
	if _, err := os.Stat(wtDir); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
	archived, err := cl.ArchiveWorkspace(ctx, resp.Workspace.ID, true, true)
	if err != nil || !archived.Archived || archived.ArchivedAt == nil {
		t.Fatalf("archive: %+v %v", archived, err)
	}
	// archiveWorkspace runs teardown and removes the worktree in the background so undo can cancel it.
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := os.Stat(wtDir)
		if os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("worktree still present after archive: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAutoArchiveLatch(t *testing.T) {
	d, _, _ := startCheckoutDaemon(t)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = true }); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	open := protocol.CheckoutStatus{PullRequest: &protocol.PullRequestInfo{State: "open", URL: "https://example.com/pr/1"}}
	d.maybeAutoArchiveMergedPR(cwd, open)
	if roots := latchedRoots(d); len(roots) != 1 || roots[0] != cwd {
		t.Fatalf("open PR not latched: %v", roots)
	}
	closed := protocol.CheckoutStatus{PullRequest: &protocol.PullRequestInfo{State: "closed", URL: "https://example.com/pr/1"}}
	d.maybeAutoArchiveMergedPR(cwd, closed)
	if roots := latchedRoots(d); len(roots) != 0 {
		t.Fatalf("closed PR kept latch: %v", roots)
	}
	d.maybeAutoArchiveMergedPR(cwd, open)
	merged := protocol.CheckoutStatus{PullRequest: &protocol.PullRequestInfo{State: "merged", URL: "https://example.com/pr/1"}}
	d.maybeAutoArchiveMergedPR(cwd, merged)
	if roots := latchedRoots(d); len(roots) != 0 {
		t.Fatalf("merged PR kept latch: %v", roots)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = false }); err != nil {
		t.Fatal(err)
	}
	d.maybeAutoArchiveMergedPR(cwd, open)
	if roots := latchedRoots(d); len(roots) != 0 {
		t.Fatalf("disabled auto-archive latched: %v", roots)
	}
}

func latchedRoots(d *Daemon) []string {
	d.prLatchMu.Lock()
	defer d.prLatchMu.Unlock()
	out := make([]string, 0, len(d.openPRLatch))
	for cwd := range d.openPRLatch {
		out = append(out, cwd)
	}
	return out
}

func TestAutoArchivePollRootsCoverWorktreeWorkspaces(t *testing.T) {
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "wt", CreateWorktree: true, BranchName: "feat/poll-me", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if roots := d.autoArchivePollRoots(); len(roots) != 0 {
		t.Fatalf("polling with auto-archive off: %v", roots)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = true }); err != nil {
		t.Fatal(err)
	}
	roots := d.autoArchivePollRoots()
	want := absRoot(resp.Workspace.Cwd)
	found := false
	for _, r := range roots {
		if r == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("worktree workspace %s not polled before any PR is latched: %v", want, roots)
	}
}

func TestMergeToBaseDefaultsToWorkspaceBaseBranch(t *testing.T) {
	repo := seedCheckoutRepo(t)
	_, cl, ctx := startCheckoutDaemon(t)
	gitCmd(t, repo, "branch", "develop")
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "wt", CreateWorktree: true, BranchName: "feat/stored-base", BaseBranch: "develop"})
	if err != nil {
		t.Fatal(err)
	}
	wt := resp.Workspace.Cwd
	if resp.Workspace.BaseBranch != "develop" {
		t.Fatalf("workspace base = %q", resp.Workspace.BaseBranch)
	}
	writeFile(t, wt, "app.txt", "feature\n")
	gitCmd(t, wt, "commit", "-am", "feat: stored base")

	res, err := cl.MergeToBase(ctx, protocol.MergeToBaseRequest{Cwd: wt})
	if err != nil || !res.Success {
		t.Fatalf("merge to stored base: %+v %v", res, err)
	}
	if got := gitCmd(t, repo, "log", "-1", "--format=%s", "develop"); got != "feat: stored base\n" {
		t.Fatalf("develop head = %q, want the feature commit", got)
	}
	if got := gitCmd(t, repo, "log", "-1", "--format=%s", "main"); got != "initial\n" {
		t.Fatalf("main moved to %q; the merge ignored the workspace base", got)
	}
}

// TestCheckoutUsesTheWorkspaceBase checks that status, diff and merge without a base all mean the workspace's one, below the checkout's root too.
func TestCheckoutUsesTheWorkspaceBase(t *testing.T) {
	repo := seedCheckoutRepo(t)
	gitCmd(t, repo, "checkout", "-b", "develop")
	writeFile(t, repo, "develop.txt", "develop\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-m", "develop")
	gitCmd(t, repo, "checkout", "-b", "feat/x")
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, sub, "x.txt", "x\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-m", "x")
	_, cl, ctx := startCheckoutDaemon(t)
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetWorkspaceBaseBranch(ctx, ws.Workspace.ID, "develop"); err != nil {
		t.Fatal(err)
	}
	for _, cwd := range []string{repo, sub} {
		if st, err := cl.CheckoutStatus(ctx, cwd, ""); err != nil || st.BaseBranch != "develop" {
			t.Fatalf("status in %s = %+v, %v; want base develop", cwd, st, err)
		}
		if st, err := cl.CheckoutStatus(ctx, cwd, "main"); err != nil || st.BaseBranch != "main" {
			t.Fatalf("status with a base in %s = %+v, %v", cwd, st, err)
		}
		if d, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: protocol.DiffModeBranchBase}); err != nil || len(d.Files) != 1 {
			t.Fatalf("diff in %s = %+v, %v; want sub/x.txt only", cwd, d.Files, err)
		}
	}
	res, err := cl.MergeToBase(ctx, protocol.MergeToBaseRequest{Cwd: sub})
	if err != nil || res.BaseBranch != "develop" {
		t.Fatalf("merge = %+v, %v; want it into develop", res, err)
	}
	if gitCmd(t, repo, "rev-parse", "develop") != gitCmd(t, repo, "rev-parse", "feat/x") {
		t.Fatal("develop did not get the work")
	}
}
