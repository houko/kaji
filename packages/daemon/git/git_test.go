//go:build !js

package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGitServiceStatusDiffCommitsWorktree(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	_, _ = runGit(ctx, repo, "config", "user.email", "test@kaji.dev")
	_, _ = runGit(ctx, repo, "config", "user.name", "Kaji Test")

	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, repo, "commit", "-m", "initial commit"); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	if !svc.IsGitRepo(ctx, repo) {
		t.Fatal("expected IsGitRepo true")
	}

	// Modify file and add untracked file.
	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("todo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st := svc.Status(ctx, repo, "main")
	if !st.Dirty || st.Branch != "main" || st.ModifiedCount != 1 || st.Untracked != 1 {
		t.Fatalf("unexpected git status: %+v", st)
	}

	diffs, err := svc.Diff(ctx, repo, protocol.DiffModeWorkingTree, "main")
	if err != nil {
		t.Fatal(err)
	}
	// The totals of the status are the totals of the changes it leads to, new files included.
	added, removed := 0, 0
	for _, f := range diffs {
		added, removed = added+f.Additions, removed+f.Deletions
	}
	if st.Additions != added || st.Deletions != removed || added != 2 || removed != 1 {
		t.Fatalf("status counts +%d -%d, its changes +%d -%d, want +2 -1", st.Additions, st.Deletions, added, removed)
	}
	if len(diffs) != 2 {
		t.Fatalf("expected 2 diff files, got %d", len(diffs))
	}

	commits, err := svc.Commits(ctx, protocol.CheckoutCommitsRequest{Cwd: repo, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Subject != "initial commit" {
		t.Fatalf("unexpected commits: %+v", commits)
	}

	// Create and remove worktree.
	wtDir, err := svc.CreateWorktree(ctx, repo, "feat/test-wt", "main", filepath.Join(tmp, "wt-1"))
	if err != nil {
		t.Fatal(err)
	}
	if !svc.IsGitRepo(ctx, wtDir) {
		t.Fatal("expected worktree to be a git repo")
	}
	if err := svc.RemoveWorktree(ctx, repo, wtDir, true); err != nil {
		t.Fatal(err)
	}
}

func TestAutoBranchNamesDoNotCollide(t *testing.T) {
	for _, title := range []string{"Lead", "A long task title that does not fit into a directory name"} {
		a, b := AutoBranchName(title), AutoBranchName(title)
		if a == b || defaultWorktreeDir("/repo", a) == defaultWorktreeDir("/repo", b) {
			t.Errorf("two tasks named %q share a branch or directory: %s and %s", title, a, b)
		}
	}
}

// TestStatusCountsNewFilesAsTheDiffDoes compares the totals of the status with those of the changes for the new files that are not plain text with a last newline.
func TestStatusCountsNewFilesAsTheDiffDoes(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	if _, err := runGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		".gitignore":      "*.log\n",
		"empty.txt":       "",
		"no newline.txt":  "one\ntwo",
		"dir/ÿ nested.go": "package dir\n",
		"picture.bin":     "a\x00b\nc\n",
		"big.txt":         strings.Repeat("0123456789\n", perFileDiffMaxBytes/11+1),
		"ignored.log":     "one\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService()
	diffs, err := svc.Diff(ctx, repo, protocol.DiffModeWorkingTree, "main")
	if err != nil {
		t.Fatal(err)
	}
	added := 0
	for _, f := range diffs {
		added += f.Additions
	}
	if st := svc.LocalStatus(ctx, repo, "main"); st.Additions != added || added != 4 {
		t.Fatalf("status counts +%d, its changes +%d, want +4", st.Additions, added)
	}
}

// A forge that does not answer says nothing about the pull request, so the branch keeps the one it had. Only the forge's own word takes it away.
func TestStatusKeepsThePullRequestWhileTheForgeIsSilent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	ctx := context.Background()
	repo, bin := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "feat/seven"}, {"-c", "user.name=Test", "-c", "user.email=test@kaji.dev", "commit", "-q", "--allow-empty", "-m", "initial"}} {
		if _, err := runGit(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	gh := func(script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	svc := NewService()
	number := func() int {
		t.Helper()
		if pr := svc.Status(ctx, repo, "main").PullRequest; pr != nil {
			return pr.Number
		}
		return 0
	}

	const found = `echo '{"number":7,"state":"OPEN","headRefName":"feat/seven","baseRefName":"main"}'`
	const offline = `echo 'error connecting to api.github.com' >&2; exit 1`
	gh(found)
	if n := number(); n != 7 {
		t.Fatalf("the status has pull request %d, want 7", n)
	}
	gh(offline)
	if n := number(); n != 7 {
		t.Errorf("offline, the status has pull request %d, want 7", n)
	}
	gh(`echo 'no pull requests found for branch "feat/seven"' >&2; exit 1`)
	if n := number(); n != 0 {
		t.Errorf("the status kept pull request %d after GitHub said there is none", n)
	}
	gh(offline)
	if n := number(); n != 0 {
		t.Errorf("pull request %d came back", n)
	}

	// The poller waits longer for GitHub than a status does, so its answer may be the only one.
	gh(found)
	if _, err := svc.PullRequestForCheckout(ctx, repo); err != nil {
		t.Fatal(err)
	}
	gh(offline)
	if n := number(); n != 7 {
		t.Errorf("the status has pull request %d after the poller found 7", n)
	}

	gh(found)
	number()
	if _, err := runGit(ctx, repo, "checkout", "-q", "-b", "feat/eight"); err != nil {
		t.Fatal(err)
	}
	gh(offline)
	if n := number(); n != 0 {
		t.Errorf("another branch shows pull request %d", n)
	}
}

// A repository nothing has been committed to has no history and no changes on its branch; asking for them is no failure.
func TestHistoryBeforeTheFirstCommit(t *testing.T) {
	ctx, repo, svc := context.Background(), t.TempDir(), NewService()
	if _, err := runGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("todo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, all := range []bool{false, true} {
		if commits, err := svc.Commits(ctx, protocol.CheckoutCommitsRequest{Cwd: repo, AllBranches: all}); err != nil || len(commits) != 0 {
			t.Errorf("commits (all branches %v): %v, %v", all, commits, err)
		}
	}
	if branches, err := svc.Branches(ctx, repo); err != nil || len(branches) != 0 {
		t.Errorf("branches: %v, %v", branches, err)
	}
	for mode, want := range map[protocol.CheckoutDiffMode]int{protocol.DiffModeAll: 1, protocol.DiffModeWorkingTree: 1, protocol.DiffModeStaged: 0, protocol.DiffModeBranchBase: 0} {
		if files, err := svc.Diff(ctx, repo, mode, "main"); err != nil || len(files) != want {
			t.Errorf("%s: %d files, %v; want %d", mode, len(files), err, want)
		}
	}
}

// TestSwitchDiscardAndUnstageEdgeCases covers mistyped names, which must fail without touching files, and a repository without a commit.
func TestSwitchDiscardAndUnstageEdgeCases(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := runGit(ctx, repo, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.email", "test@kaji.dev")
	git("config", "user.name", "Kaji Test")
	write("notes", "one\n")
	write("other", "one\n")
	svc := NewService()

	git("add", "-A")
	if err := svc.Unstage(ctx, repo, []string{"notes"}); err != nil {
		t.Fatalf("unstage a file before the first commit: %v", err)
	}
	if got := git("diff", "--cached", "--name-only"); got != "other" {
		t.Fatalf("staged %q, want other", got)
	}
	if err := svc.Unstage(ctx, repo, nil); err != nil {
		t.Fatalf("unstage all before the first commit: %v", err)
	}
	if got := git("diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("still staged: %q", got)
	}
	git("add", "-A")
	git("commit", "-m", "initial")

	write("notes", "two\n")
	for _, name := range []string{"notes", "-f"} {
		if err := svc.SwitchBranch(ctx, repo, name, false); err == nil {
			t.Fatalf("switching to %q, which is no branch, succeeded", name)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "notes")); string(got) != "two\n" {
		t.Fatalf("a mistyped branch name threw the changes of the file away: %q", got)
	}
	git("branch", "feat/x")
	if err := svc.SwitchBranch(ctx, repo, "feat/x", false); err != nil {
		t.Fatal(err)
	}
	if got := svc.CurrentBranch(ctx, repo); got != "feat/x" {
		t.Fatalf("on %q, want feat/x", got)
	}

	if err := svc.Discard(ctx, repo, []string{"nosuch"}); err == nil {
		t.Fatal("discarding a file that does not exist succeeded")
	}
	write("new", "x\n")
	if err := svc.Discard(ctx, repo, []string{"notes", "new"}); err != nil {
		t.Fatal(err)
	}
	if got := git("status", "--porcelain"); got != "" {
		t.Fatalf("not discarded: %q", got)
	}
}
