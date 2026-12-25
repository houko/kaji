//go:build !js

package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// withOrigin gives the test repository a bare origin holding main, and a second clone that pushes to it as another machine would.
func withOrigin(r *testRepo) (other string) {
	r.t.Helper()
	origin := filepath.Join(r.root, "origin.git")
	r.git("init", "--bare", "-b", "main", origin)
	r.git("remote", "add", "origin", origin)
	r.git("push", "-u", "origin", "main")
	other = filepath.Join(r.root, "other")
	r.gitIn(r.root, "clone", "-q", origin, other)
	r.gitIn(other, "config", "user.email", "other@kaji.dev")
	r.gitIn(other, "config", "user.name", "Other")
	r.gitIn(other, "config", "commit.gpgsign", "false")
	return other
}

func TestPullRebaseReplaysLocalCommits(t *testing.T) {
	r := newTestRepo(t)
	other := withOrigin(r)
	r.writeIn(other, "remote.txt", "from the remote\n")
	r.gitIn(other, "add", "-A")
	r.gitIn(other, "commit", "-qm", "remote change")
	r.gitIn(other, "push", "-q")
	r.write("local.txt", "local\n")
	r.commitAll("local change")
	r.git("fetch", "-q")

	if err := r.svc.Pull(r.ctx, r.dir); err == nil {
		t.Fatal("a fast-forward-only pull of a diverged branch should fail")
	}
	if err := r.svc.PullRebase(r.ctx, r.dir); err != nil {
		t.Fatalf("pull --rebase: %v", err)
	}
	if got := r.git("log", "--format=%s", "-2"); got != "local change\nremote change" {
		t.Fatalf("history after rebase = %q", got)
	}
	if st := r.svc.LocalStatus(r.ctx, r.dir, "main"); st.Ahead != 1 || st.Behind != 0 {
		t.Fatalf("ahead/behind after rebase = %d/%d, want 1/0", st.Ahead, st.Behind)
	}
}

func TestForcePushUsesLease(t *testing.T) {
	r := newTestRepo(t)
	other := withOrigin(r)
	r.git("checkout", "-q", "-b", "feat/x")
	r.write("feature.txt", "v1\n")
	r.commitAll("feature v1")
	r.git("push", "-q", "-u", "origin", "feat/x")

	// Amending a pushed commit needs a force push, which the lease allows while the remote branch is where this checkout last saw it.
	r.write("feature.txt", "v2\n")
	r.git("commit", "-q", "-a", "--amend", "-m", "feature v2")
	if err := r.svc.Push(r.ctx, r.dir); checkoutCode(err) != protocol.CheckoutErrPushRejected {
		t.Fatalf("plain push of a rewritten branch = %v, want PUSH_REJECTED", err)
	}
	if err := r.svc.ForcePush(r.ctx, r.dir); err != nil {
		t.Fatalf("force push: %v", err)
	}
	if got := r.gitIn(other, "ls-remote", "origin", "refs/heads/feat/x"); got == "" || got[:40] != r.git("rev-parse", "HEAD") {
		t.Fatalf("remote feat/x = %q, want %s", got, r.git("rev-parse", "HEAD"))
	}

	// Once someone else moved the remote branch unseen, the lease refuses to overwrite their commit.
	r.gitIn(other, "fetch", "-q", "origin", "feat/x:feat/x")
	r.gitIn(other, "checkout", "-q", "feat/x")
	r.writeIn(other, "theirs.txt", "theirs\n")
	r.gitIn(other, "add", "-A")
	r.gitIn(other, "commit", "-qm", "their change")
	r.gitIn(other, "push", "-q", "origin", "feat/x")
	r.write("feature.txt", "v3\n")
	r.git("commit", "-q", "-a", "--amend", "-m", "feature v3")
	if err := r.svc.ForcePush(r.ctx, r.dir); checkoutCode(err) != protocol.CheckoutErrPushRejected {
		t.Fatalf("force push over an unseen remote commit = %v, want PUSH_REJECTED", err)
	}
}

func TestForcePushRefusesFetchedCommits(t *testing.T) {
	r := newTestRepo(t)
	other := withOrigin(r)
	r.git("checkout", "-q", "-b", "feat/x")
	r.write("feature.txt", "v1\n")
	r.commitAll("feature v1")
	r.git("push", "-q", "-u", "origin", "feat/x")
	r.gitIn(other, "fetch", "-q", "origin", "feat/x:feat/x")
	r.gitIn(other, "checkout", "-q", "feat/x")
	r.gitIn(other, "commit", "-q", "--allow-empty", "-m", "their change")
	r.gitIn(other, "push", "-q", "origin", "feat/x")

	// Kaji fetches the branch by itself, after which the lease alone would let the push through.
	r.git("fetch", "-q", "origin")
	r.git("commit", "-q", "--amend", "-m", "feature v2")
	err := r.svc.ForcePush(r.ctx, r.dir)
	if checkoutCode(err) != protocol.CheckoutErrPushRejected || !strings.Contains(err.Error(), behindRemoteMessage) {
		t.Fatalf("force push over a fetched commit = %v, want PUSH_REJECTED", err)
	}
	if got := r.git("ls-remote", "origin", "refs/heads/feat/x"); !strings.HasPrefix(got, r.gitIn(other, "rev-parse", "HEAD")) {
		t.Fatalf("remote feat/x = %q, want their commit", got)
	}

	// Rewriting a branch that took their commit in may replace it.
	r.git("reset", "-q", "--hard", "origin/feat/x")
	r.git("commit", "-q", "--allow-empty", "--amend", "-m", "their change, reworded")
	if err := r.svc.ForcePush(r.ctx, r.dir); err != nil {
		t.Fatalf("force push of an integrated branch: %v", err)
	}
}

func TestForcePushOfRenamedPullRequestBranch(t *testing.T) {
	f := newPRFixture(t)
	installFakeGH(t, `{"data":{"repository":{"pullRequest":{"number":9,"baseRefName":"main","headRefName":"dark-tokens","isCrossRepository":true,"headRepositoryOwner":{"login":"Contrib"},"headRepository":{"sshUrl":"","url":"`+f.fork+`"}}}}}`)
	r := &testRepo{t: t, dir: f.repo, ctx: context.Background(), svc: NewService(), root: filepath.Dir(f.repo)}
	r.git("config", "user.email", "test@kaji.dev")
	r.git("config", "user.name", "Kaji Test")
	res, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: f.repo, CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 9}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "contrib/dark-tokens" {
		t.Fatalf("branch = %q", res.Branch)
	}
	head := func(dir, rev string) string { return r.gitIn(dir, "rev-parse", rev) }
	amend := func(msg string) { r.gitIn(res.Path, "commit", "-q", "--allow-empty", "--amend", "-m", msg) }
	amend("tokens, reworded")
	if err := r.svc.ForcePush(r.ctx, res.Path); err != nil {
		t.Fatalf("force push to the fork: %v", err)
	}
	if head(f.fork, "dark-tokens") != head(res.Path, "HEAD") {
		t.Fatal("the fork did not get the rewritten branch")
	}

	theirs := filepath.Join(r.root, "theirs")
	r.gitIn(r.root, "clone", "-q", "-b", "dark-tokens", f.fork, theirs)
	r.gitIn(theirs, "-c", "user.name=Other", "-c", "user.email=other@kaji.dev", "commit", "-q", "--allow-empty", "-m", "their change")
	r.gitIn(theirs, "push", "-q", "origin", "dark-tokens")
	amend("tokens, reworded again")
	for _, step := range []string{"unseen", "fetched"} {
		if step == "fetched" {
			r.gitIn(res.Path, "fetch", "-q", "kaji-pr-9")
		}
		if err := r.svc.ForcePush(r.ctx, res.Path); checkoutCode(err) != protocol.CheckoutErrPushRejected {
			t.Fatalf("force push over an %s commit = %v, want PUSH_REJECTED", step, err)
		}
		if head(f.fork, "dark-tokens") != head(theirs, "HEAD") {
			t.Fatalf("the force push removed the %s commit", step)
		}
	}
}

func TestForcePushWithOldGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake git is a shell script")
	}
	r := newTestRepo(t)
	withOrigin(r)
	r.git("commit", "-q", "--amend", "-m", "initial, reworded")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n[ \"$a\" = --force-if-includes ] && { echo \"error: unknown option \\`force-if-includes'\" >&2; exit 129; }\ndone\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := r.svc.ForcePush(r.ctx, r.dir); err != nil {
		t.Fatalf("force push with a git without --force-if-includes: %v", err)
	}
	if got := r.git("ls-remote", "origin", "refs/heads/main"); !strings.HasPrefix(got, r.git("rev-parse", "HEAD")) {
		t.Fatalf("remote main = %q", got)
	}
}

func TestPushOfBranchWithUpstreamOfAnotherName(t *testing.T) {
	for _, pushDefault := range []string{"simple", "current", "upstream", "matching"} {
		t.Run("push.default="+pushDefault, func(t *testing.T) { pushOfBranchWithUpstreamOfAnotherName(t, pushDefault) })
	}
}

func pushOfBranchWithUpstreamOfAnotherName(t *testing.T, pushDefault string) {
	r := newTestRepo(t)
	r.git("config", "push.default", pushDefault)
	other := withOrigin(r)
	base := r.git("rev-parse", "main")
	upstream := func(branch string) string {
		return r.git("for-each-ref", "--format=%(upstream)", "refs/heads/"+branch)
	}
	wt, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/new", "origin/main", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := upstream("feat/new"); got != "" {
		t.Fatalf("a branch started from origin/main tracks %s", got)
	}
	pushed := func(branch string) {
		t.Helper()
		r.gitIn(wt, "commit", "-q", "--allow-empty", "-m", branch)
		if err := r.svc.Push(r.ctx, wt); err != nil {
			t.Fatalf("push %s: %v", branch, err)
		}
		if got := r.git("ls-remote", "origin", "refs/heads/"+branch); !strings.HasPrefix(got, r.gitIn(wt, "rev-parse", "HEAD")) {
			t.Fatalf("remote %s = %q", branch, got)
		}
		if got := upstream(branch); got != "refs/remotes/origin/"+branch {
			t.Fatalf("%s tracks %q", branch, got)
		}
	}
	pushed("feat/new")
	r.gitIn(wt, "branch", "-m", "feat/renamed")
	pushed("feat/renamed")
	// A worktree of an older Kaji tracks the base it started from.
	r.gitIn(wt, "branch", "-q", "--set-upstream-to", "origin/main")
	pushed("feat/renamed")
	if got := r.git("ls-remote", "origin", "refs/heads/main"); !strings.HasPrefix(got, base) {
		t.Fatalf("remote main moved to %q", got)
	}

	// A branch taken over from origin under its own name still tracks it.
	r.gitIn(other, "push", "-q", "origin", "main:refs/heads/feat/theirs")
	r.git("fetch", "-q", "origin")
	if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/theirs", "origin/feat/theirs", ""); err != nil {
		t.Fatal(err)
	}
	if got := upstream("feat/theirs"); got != "refs/remotes/origin/feat/theirs" {
		t.Fatalf("feat/theirs tracks %q", got)
	}
}
