//go:build !windows && !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func setDuration(t *testing.T, d *time.Duration, to time.Duration) {
	t.Helper()
	old := *d
	*d = to
	t.Cleanup(func() { *d = old })
}

// hook installs script as the repository's post-checkout hook, "" for none.
func (r *testRepo) hook(script string) {
	r.t.Helper()
	dir := filepath.Join(r.root, "hooks")
	r.git("config", "core.hooksPath", dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "post-checkout"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) wantNothingLeft(dir, branch string) {
	r.t.Helper()
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		r.t.Errorf("the directory is still there: %v", err)
	}
	if list := r.git("worktree", "list", "--porcelain"); strings.Count(list, "worktree ") != 1 {
		r.t.Errorf("git still lists the worktree:\n%s", list)
	}
	if localBranchExists(r.ctx, r.dir, branch) {
		r.t.Errorf("branch %s is still there", branch)
	}
}

func wantAddError(t *testing.T, err error, message string) {
	t.Helper()
	var failed *WorktreeAddError
	if !errors.As(err, &failed) || !strings.Contains(err.Error(), message) {
		t.Fatalf("error = %v, want a WorktreeAddError that says %q", err, message)
	}
	if failed.Left {
		t.Fatalf("something was left: %v", err)
	}
}

func TestWorktreeAddMayTakeLongerThanOtherGitCommands(t *testing.T) {
	r := newTestRepo(t)
	r.hook("sleep 4")
	setDuration(t, &gitTimeout, 3*time.Second)
	dir, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/slow", "main", filepath.Join(r.root, "wt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.gitIn(dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "feat/slow" {
		t.Fatalf("branch = %s", got)
	}
}

func TestWorktreeAddThatRunsOutOfTimeLeavesNothing(t *testing.T) {
	for name, script := range map[string]string{
		"hook that stops when asked": "sleep 60",
		"hook that does not stop":    "trap '' TERM; while :; do echo busy; echo late > late.txt; sleep 0.1; done",
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			r.hook(script)
			setDuration(t, &worktreeAddTimeout, 2*time.Second)
			setDuration(t, &gitGrace, time.Second)
			dir := filepath.Join(r.root, "wt")
			start := time.Now()
			_, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/slow", "main", dir)
			wantAddError(t, err, "took longer than")
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("error = %v, want a deadline", err)
			}
			if took := time.Since(start); took > 40*time.Second {
				t.Fatalf("it took %s to give up", took)
			}
			r.wantNothingLeft(dir, "feat/slow")

			r.hook("")
			worktreeAddTimeout = time.Minute
			if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/slow", "main", dir); err != nil {
				t.Fatalf("the same worktree could not be created afterwards: %v", err)
			}
		})
	}
}

func TestWorktreeAddDoesNotWaitForWhatItsHookLeftRunning(t *testing.T) {
	r := newTestRepo(t)
	r.hook("sleep 30 &")
	setDuration(t, &gitGrace, 200*time.Millisecond)
	start := time.Now()
	if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/index", "main", filepath.Join(r.root, "wt")); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 25*time.Second {
		t.Fatalf("it waited %s", took)
	}
}

func TestCanceledWorktreeAddLeavesNothing(t *testing.T) {
	r := newTestRepo(t)
	r.hook("touch ../started; sleep 60")
	dir := filepath.Join(r.root, "wt")
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(r.root, "started")); err == nil {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	_, err := r.svc.AddWorktree(ctx, r.dir, "feat/canceled", "main", dir)
	wantAddError(t, err, "stopped before it finished")
	r.wantNothingLeft(dir, "feat/canceled")
}

// Another git process that adds a worktree at the same moment leaves the commondir file of its record empty until it has written it, and git gives up when it reads one like that.
func TestWorktreeAddWaitsForAnotherOneBeingWritten(t *testing.T) {
	half := func(t *testing.T) (r *testRepo, finish func()) {
		r = newTestRepo(t)
		r.git("worktree", "add", "-b", "other", filepath.Join(r.root, "other"))
		file := filepath.Join(r.dir, ".git", "worktrees", "other", "commondir")
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return r, func() { _ = os.WriteFile(file, []byte("../..\n"), 0o644) }
	}
	t.Run("new branch", func(t *testing.T) {
		r, finish := half(t)
		time.AfterFunc(250*time.Millisecond, finish)
		dir := filepath.Join(r.root, "wt")
		if err := r.svc.addWorktree(r.ctx, r.dir, dir, "feat/new", true, "-b", "feat/new", dir, "main"); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(r.git("-C", dir, "branch", "--show-current")); got != "feat/new" {
			t.Errorf("the worktree is on %q", got)
		}
	})
	t.Run("branch made before the worktree", func(t *testing.T) {
		r, finish := half(t)
		r.git("update-ref", "refs/heads/feat/fetched", "main")
		time.AfterFunc(250*time.Millisecond, finish)
		dir := filepath.Join(r.root, "wt")
		if err := r.svc.addWorktree(r.ctx, r.dir, dir, "feat/fetched", true, dir, "feat/fetched"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("deleting a branch", func(t *testing.T) {
		r, finish := half(t)
		r.git("update-ref", "refs/heads/feat/old", "main")
		time.AfterFunc(250*time.Millisecond, finish)
		if _, err := runGit(r.ctx, r.dir, "branch", "-D", "--", "feat/old"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("record that stays broken", func(t *testing.T) {
		r, finish := half(t)
		dir := filepath.Join(r.root, "wt")
		start := time.Now()
		err := r.svc.addWorktree(r.ctx, r.dir, dir, "feat/new", true, "-b", "feat/new", dir, "main")
		var failed *WorktreeAddError
		if !errors.As(err, &failed) || !strings.Contains(err.Error(), "commondir") {
			t.Fatalf("error = %v, want a WorktreeAddError that names the file", err)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("gave up after %v", d)
		}
		finish()
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the directory is still there: %v", err)
		}
		// Newer versions of git create the branch before they give up, and nothing can delete it while the record is broken.
		if localBranchExists(r.ctx, r.dir, "feat/new") && !failed.Left {
			t.Error("the branch is still there and the error does not say that something was left")
		}
	})
}

func TestFailedWorktreeAddKeepsWhatWasThereBefore(t *testing.T) {
	t.Run("branch and empty directory", func(t *testing.T) {
		r := newTestRepo(t)
		r.git("branch", "feat/mine")
		r.hook("echo no lfs here >&2; exit 2")
		dir := filepath.Join(r.root, "wt")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/mine", "main", dir)
		wantAddError(t, err, "post-checkout hook failed: no lfs here")
		if !localBranchExists(r.ctx, r.dir, "feat/mine") {
			t.Error("the branch that existed before was deleted")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("the empty directory: %v, %v", entries, err)
		}
	})
	t.Run("branch git could not look up", func(t *testing.T) {
		r := newTestRepo(t)
		r.git("branch", "feat/mine")
		ctx, cancel := context.WithCancel(r.ctx)
		cancel()
		if _, err := r.svc.AddWorktree(ctx, r.dir, "feat/mine", "main", filepath.Join(r.root, "wt")); err == nil {
			t.Fatal("created a worktree for a request that was canceled")
		}
		if !localBranchExists(r.ctx, r.dir, "feat/mine") {
			t.Error("the branch that existed before was deleted")
		}
	})
	t.Run("directory with files", func(t *testing.T) {
		r := newTestRepo(t)
		r.writeIn(r.root, "wt/notes.txt", "mine\n")
		dir := filepath.Join(r.root, "wt")
		_, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/new", "main", dir)
		wantAddError(t, err, dir+" already exists")
		if b, err := os.ReadFile(filepath.Join(dir, "notes.txt")); err != nil || string(b) != "mine\n" {
			t.Errorf("the file in it: %q, %v", b, err)
		}
		if localBranchExists(r.ctx, r.dir, "feat/new") {
			t.Error("the new branch was left")
		}
	})
	t.Run("branch in use", func(t *testing.T) {
		r := newTestRepo(t)
		_, err := r.svc.CreateWorktree(r.ctx, r.dir, "main", "main", filepath.Join(r.root, "wt"))
		wantAddError(t, err, "branch main is already checked out in")
		if !localBranchExists(r.ctx, r.dir, "main") {
			t.Error("the branch was deleted")
		}
	})
	t.Run("record of a missing worktree", func(t *testing.T) {
		r := newTestRepo(t)
		dir := filepath.Join(r.root, "wt")
		r.git("worktree", "add", "-b", "feat/away", dir)
		if err := os.Rename(dir, dir+"-unplugged"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.svc.CreateWorktree(r.ctx, r.dir, "feat/new", "main", dir); err == nil {
			t.Fatal("created a worktree over the record of another one")
		}
		if list := r.git("worktree", "list", "--porcelain"); !strings.Contains(list, "refs/heads/feat/away") {
			t.Errorf("the record was dropped:\n%s", list)
		}
		if localBranchExists(r.ctx, r.dir, "feat/new") {
			t.Error("the new branch was left")
		}
	})
}

func TestFailedCheckoutOfARemoteBranchLeavesNothing(t *testing.T) {
	r := newRemoteRepo(t)
	r.pushFromOther("feat/theirs", "theirs.txt")
	r.hook("exit 1")
	dir := filepath.Join(r.root, "wt")
	req := protocol.WorktreeCreateRequest{RepoRoot: r.dir, Action: protocol.WorktreeActionCheckout, RefName: "feat/theirs", TargetDir: dir}
	_, err := r.svc.CreateWorktreeFromRequest(r.ctx, req)
	wantAddError(t, err, "post-checkout hook failed")
	r.wantNothingLeft(dir, "feat/theirs")
	r.hook("")
	if _, err := r.svc.CreateWorktreeFromRequest(r.ctx, req); err != nil {
		t.Fatal(err)
	}
}
