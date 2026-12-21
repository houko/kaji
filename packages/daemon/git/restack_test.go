//go:build !js

package git

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// restackRepo is a repository whose feature branch carries three commits beyond main.
func restackRepo(t *testing.T) *testRepo {
	t.Helper()
	r := newTestRepo(t)
	r.git("checkout", "-q", "-b", "feat/greeting")
	r.write("greet.go", "package main\n")
	r.commitAll("feat: add greet")
	r.write("greet.go", "package main\n\nfunc greet() string { return \"hi\" }\n")
	r.commitAll("wip")
	r.write("greet_test.go", "package main\n")
	r.commitAll("test: cover greet")
	return r
}

func TestPrepareRestackRecordsHeadAndSavesBackupRef(t *testing.T) {
	r := restackRepo(t)
	now := time.Unix(1_800_000_000, 0)
	got, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "feat/greeting" || got.Base != "main" || got.OldCommits != 3 || got.Pushed {
		t.Fatalf("restack = %+v", got)
	}
	if got.OldHead != r.git("rev-parse", "HEAD") || got.OldTree != r.git("rev-parse", "HEAD^{tree}") || got.MergeBase != r.git("rev-parse", "main") {
		t.Fatalf("recorded head, tree or merge base wrong: %+v", got)
	}
	if got.BackupRef != "refs/kaji/restack/1800000000" || r.git("rev-parse", got.BackupRef) != got.OldHead {
		t.Fatalf("backup ref %q does not hold the old head", got.BackupRef)
	}
	// A second restack in the same second takes the next free ref instead of overwriting the first.
	again, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", now)
	if err != nil {
		t.Fatal(err)
	}
	if again.BackupRef != "refs/kaji/restack/1800000001" {
		t.Fatalf("second backup ref = %q", again.BackupRef)
	}
	r.svc.DeleteRestackRef(r.ctx, again)
	if _, err := runGit(r.ctx, r.dir, "rev-parse", "--verify", "--quiet", again.BackupRef); err == nil {
		t.Fatal("DeleteRestackRef left the ref")
	}
}

func TestPrepareRestackRefusals(t *testing.T) {
	r := restackRepo(t)
	r.write("greet.go", "package main // edited\n")
	if _, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now()); !errors.Is(err, ErrRestackDirty) {
		t.Fatalf("dirty tracked file: err = %v, want ErrRestackDirty", err)
	}
	r.git("checkout", "--", "greet.go")
	// Untracked files are in no commit, so they do not block a restack.
	r.write("notes.txt", "scratch\n")
	if _, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now()); err != nil {
		t.Fatalf("untracked file: %v", err)
	}
	r.git("checkout", "-q", "-b", "feat/empty", "main")
	if _, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now()); !errors.Is(err, ErrRestackNoCommits) {
		t.Fatalf("no commits: err = %v, want ErrRestackNoCommits", err)
	}
	r.git("checkout", "-q", "main")
	if _, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now()); err == nil {
		t.Fatal("restacking the base branch itself should be refused")
	}
}

func TestVerifyRestackEqualAndMismatch(t *testing.T) {
	r := restackRepo(t)
	rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A rewrite into one commit keeps the tree.
	r.git("reset", "--soft", rs.MergeBase)
	r.git("commit", "-q", "-m", "feat: add greet with tests")
	equal, err := r.svc.VerifyRestack(r.ctx, rs)
	if err != nil {
		t.Fatal(err)
	}
	if equal.Status != protocol.RestackEqual || equal.NewCommits != 1 || equal.NewHead != r.git("rev-parse", "HEAD") || len(equal.Files) != 0 {
		t.Fatalf("equal restack = %+v", equal)
	}

	// A rewrite that also changed a file is a mismatch listing that file, and the reset restores the old head.
	r.write("greet.go", "package main\n\nfunc greet() string { return \"hello\" }\n")
	r.commitAll("fix: say hello")
	mismatch, err := r.svc.VerifyRestack(r.ctx, rs)
	if err != nil {
		t.Fatal(err)
	}
	if mismatch.Status != protocol.RestackMismatch || mismatch.NewCommits != 2 || len(mismatch.Files) != 1 || mismatch.Files[0].Path != "greet.go" || mismatch.Files[0].Additions != 1 || mismatch.Files[0].Deletions != 1 {
		t.Fatalf("mismatched restack = %+v", mismatch)
	}
	// The reset only discards the rewrite: uncommitted edits and commits made after the restack block it.
	r.write("greet.go", "package main // edited after the restack\n")
	if err := r.svc.ResetRestack(r.ctx, mismatch); !errors.Is(err, ErrRestackResetDirty) {
		t.Fatalf("reset with uncommitted changes: err = %v, want ErrRestackResetDirty", err)
	}
	r.commitAll("feat: more work")
	if err := r.svc.ResetRestack(r.ctx, mismatch); err == nil {
		t.Fatal("a reset of a branch with commits made after the restack should be refused")
	}
	r.git("reset", "-q", "--hard", mismatch.NewHead)
	if err := r.svc.ResetRestack(r.ctx, mismatch); err != nil {
		t.Fatal(err)
	}
	if r.git("rev-parse", "HEAD") != rs.OldHead {
		t.Fatal("reset did not restore the old head")
	}
	r.git("checkout", "-q", "main")
	if err := r.svc.ResetRestack(r.ctx, mismatch); err == nil {
		t.Fatal("a reset on another branch than the restacked one should be refused")
	}
}

func TestPrepareRestackNotesPushedBranch(t *testing.T) {
	r := restackRepo(t)
	origin := filepath.Join(r.root, "origin.git")
	r.gitIn(r.root, "init", "-q", "--bare", "-b", "main", origin)
	r.git("remote", "add", "origin", origin)
	r.git("push", "-q", "-u", "origin", "main", "feat/greeting")
	rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !rs.Pushed {
		t.Fatal("a branch whose upstream holds its commits should be marked pushed")
	}
	if got := r.svc.BranchRemote(r.ctx, r.dir, "main"); got != "origin" {
		t.Fatalf("BranchRemote(main) = %q", got)
	}
}
