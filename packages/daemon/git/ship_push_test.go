//go:build !js

package git

import (
	"path/filepath"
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
