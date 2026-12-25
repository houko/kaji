//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkoutState is everything a refused or failed merge must leave alone: branch, commit, index, files and an operation in progress.
func checkoutState(t *testing.T, r *testRepo, dir string) string {
	t.Helper()
	var b strings.Builder
	for _, args := range [][]string{{"rev-parse", "--abbrev-ref", "HEAD"}, {"rev-parse", "HEAD"}, {"status", "--porcelain"}, {"diff", "--cached"}, {"diff"}, {"branch", "--format=%(refname) %(objectname)"}} {
		b.WriteString(r.gitIn(dir, args...) + "\n")
	}
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "SQUASH_MSG"} {
		path := r.gitIn(dir, "rev-parse", "--path-format=absolute", "--git-path", marker)
		if _, err := os.Stat(path); err == nil {
			b.WriteString(marker + "\n")
		}
	}
	return b.String()
}

// divergedRepo is a repository on feat, which has feat.txt and changed app.txt, while main changed app.txt too when conflicting is set and other.txt always.
func divergedRepo(t *testing.T, feat string, conflicting bool) *testRepo {
	t.Helper()
	r := newTestRepo(t)
	r.write("notes.txt", "notes\n")
	r.commitAll("notes")
	r.git("checkout", "-q", "-b", feat)
	r.write("feat.txt", "feat\n")
	r.write("app.txt", "feat side\n")
	r.commitAll("feat")
	r.git("checkout", "-q", "main")
	r.write("other.txt", "other\n")
	if conflicting {
		r.write("app.txt", "main side\n")
	}
	r.commitAll("main")
	r.git("checkout", "-q", feat)
	return r
}

func TestMergeRefusesDuringAnotherOperation(t *testing.T) {
	allowDirty := false
	for _, op := range []string{"merge", "cherry-pick"} {
		t.Run(op, func(t *testing.T) {
			r := divergedRepo(t, "feat", true)
			wt := filepath.Join(r.root, "wt")
			r.git("worktree", "add", "-q", "-b", "side", wt, "feat")
			r.writeIn(wt, "side.txt", "side\n")
			r.gitIn(wt, "add", "-A")
			r.gitIn(wt, "commit", "-q", "-m", "side")

			// The checkout of main waits in the operation, one file half resolved and another edit staged.
			r.git("checkout", "-q", "main")
			if _, err := runGit(r.ctx, r.dir, op, "feat"); err == nil {
				t.Fatal("expected a conflict")
			}
			r.write("app.txt", "half resolved\n")
			r.write("notes.txt", "staged\n")
			r.git("add", "notes.txt")
			before := checkoutState(t, r, r.dir)

			attempts := map[string]func() error{
				"merge to base from another worktree": func() error {
					_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: wt, BaseRef: "main", RequireCleanTarget: true})
					return err
				},
				"merge from base": func() error {
					return r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "side", RequireCleanTarget: &allowDirty})
				},
				"merge branch": func() error {
					_, err := r.svc.MergeBranch(r.ctx, r.dir, "side")
					return err
				},
			}
			for name, attempt := range attempts {
				if err := attempt(); checkoutCode(err) != protocol.CheckoutErrNotAllowed || !strings.Contains(err.Error(), op) {
					t.Fatalf("%s = %v, want it refused because of the %s", name, err, op)
				}
				if after := checkoutState(t, r, r.dir); after != before {
					t.Fatalf("%s changed the checkout from\n%s\nto\n%s", name, before, after)
				}
			}
		})
	}
}

// Git itself would go on and drop the merge or cherry-pick, so that main does not count as merged after the next commit.
func TestCreatingABranchAndStashingKeepTheOperation(t *testing.T) {
	for _, op := range []string{"merge", "cherry-pick", "rebase"} {
		t.Run(op, func(t *testing.T) {
			r := divergedRepo(t, "feat", true)
			if _, err := runGit(r.ctx, r.dir, op, "main"); err == nil {
				t.Fatal("expected a conflict")
			}
			for _, resolved := range []bool{false, true} {
				if resolved {
					r.write("app.txt", "both sides\n")
					r.git("add", "app.txt")
				}
				before := checkoutState(t, r, r.dir)
				if err := r.svc.SwitchBranch(r.ctx, r.dir, "new", true); err == nil || !strings.Contains(err.Error(), "cannot switch branch while") {
					t.Fatalf("creating a branch, resolved %v = %v, want it refused", resolved, err)
				}
				if _, err := r.svc.Stash(r.ctx, r.dir, "push", ""); checkoutCode(err) != protocol.CheckoutErrNotAllowed || !strings.Contains(err.Error(), op) {
					t.Fatalf("stash push, resolved %v = %v, want it refused because of the %s", resolved, err, op)
				}
				if after := checkoutState(t, r, r.dir); after != before {
					t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
				}
			}
		})
	}
	r := newTestRepo(t)
	r.write("app.txt", "edited\n")
	if err := r.svc.SwitchBranch(r.ctx, r.dir, "new", true); err != nil || r.svc.CurrentBranch(r.ctx, r.dir) != "new" || r.git("status", "--porcelain") != "M app.txt" {
		t.Fatalf("creating a branch = %v", err)
	}
}

func TestMergeToBaseRefusesUncommittedChanges(t *testing.T) {
	for _, strategy := range []string{protocol.MergeMethodMerge, protocol.MergeMethodSquash} {
		t.Run(strategy, func(t *testing.T) {
			// The branch name must not read as git reporting a conflict.
			r := divergedRepo(t, "fix/conflict", false)
			r.write("notes.txt", "staged\n")
			r.write("added.txt", "new\n")
			r.git("add", "-A")
			before := checkoutState(t, r, r.dir)
			_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: strategy})
			if checkoutCode(err) != protocol.CheckoutErrNotAllowed {
				t.Fatalf("merge with staged changes = %v, want it refused", err)
			}
			if after := checkoutState(t, r, r.dir); after != before {
				t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
			}

			// Staged work in the worktree that has main, which a fast-forward would take along.
			r = newTestRepo(t)
			wt := filepath.Join(r.root, "wt")
			r.git("worktree", "add", "-q", "-b", "feat", wt)
			r.writeIn(wt, "feat.txt", "feat\n")
			r.gitIn(wt, "add", "-A")
			r.gitIn(wt, "commit", "-q", "-m", "feat")
			r.write("wip.txt", "wip\n")
			r.git("add", "wip.txt")
			before = checkoutState(t, r, r.dir)
			_, err = r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: wt, BaseRef: "main", Strategy: strategy, RequireCleanTarget: true})
			if checkoutCode(err) != protocol.CheckoutErrNotAllowed || !strings.Contains(err.Error(), "uncommitted changes") {
				t.Fatalf("merge into a worktree with staged changes = %v, want it refused", err)
			}
			if after := checkoutState(t, r, r.dir); after != before {
				t.Fatalf("the worktree of main changed from\n%s\nto\n%s", before, after)
			}

			// An untracked file is not at risk.
			r.git("rm", "-q", "--cached", "wip.txt")
			if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: wt, BaseRef: "main", Strategy: strategy}); err != nil {
				t.Fatalf("merge next to an untracked file: %v", err)
			}
			if got := r.git("status", "--porcelain"); got != "?? wip.txt" {
				t.Fatalf("status after the merge = %q", got)
			}
		})
	}
}

func TestMergeToBaseNeedsABranch(t *testing.T) {
	r := newTestRepo(t)
	r.git("tag", "v1")
	r.write("notes.txt", "notes\n")
	r.commitAll("notes")
	r.git("checkout", "-q", "-b", "feat")
	r.write("feat.txt", "feat\n")
	r.commitAll("feat")
	before := checkoutState(t, r, r.dir)
	for _, base := range []string{"notes.txt", "v1", "nope", "HEAD"} {
		_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: base})
		if err == nil || err.Error() != "branch not found: "+base {
			t.Fatalf("merge into %q = %v, want branch not found", base, err)
		}
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
	}
	// With unsaved edits, the file of that name kept them.
	r.write("notes.txt", "edited\n")
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "notes.txt"}); err == nil {
		t.Fatal("merged into a file")
	}
	if got, _ := os.ReadFile(filepath.Join(r.dir, "notes.txt")); string(got) != "edited\n" {
		t.Fatalf("notes.txt = %q, want the edit kept", got)
	}
}

func TestFailedMergeIsUndone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hooks are shell scripts")
	}
	for _, elsewhere := range []bool{false, true} {
		for _, strategy := range []string{protocol.MergeMethodMerge, protocol.MergeMethodSquash} {
			r := divergedRepo(t, "feat", false)
			cwd, base := r.dir, r.dir
			if elsewhere {
				base = filepath.Join(r.root, "main")
				r.git("worktree", "add", "-q", base, "main")
			}
			// The hook changes a file before it fails, as a formatter does.
			hook := "echo formatted >> feat.txt\necho 'not today' >&2\nexit 1\n"
			installHook(t, r.dir, "pre-commit", hook)
			installHook(t, r.dir, "pre-merge-commit", hook)
			beforeCwd, beforeBase := checkoutState(t, r, cwd), checkoutState(t, r, base)
			_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: cwd, BaseRef: "main", Strategy: strategy})
			if err == nil || !strings.Contains(err.Error(), "not today") {
				t.Fatalf("%s with a failing hook = %v", strategy, err)
			}
			if after := checkoutState(t, r, base); after != beforeBase {
				t.Fatalf("%s left the worktree of main at\n%s\nwant\n%s", strategy, after, beforeBase)
			}
			if after := checkoutState(t, r, cwd); after != beforeCwd {
				t.Fatalf("%s left the checkout at\n%s\nwant\n%s", strategy, after, beforeCwd)
			}
		}
	}

	r := divergedRepo(t, "feat", false)
	installHook(t, r.dir, "pre-merge-commit", "exit 1\n")
	before := checkoutState(t, r, r.dir)
	if _, err := r.svc.MergeBranch(r.ctx, r.dir, "main"); err == nil {
		t.Fatal("the hook did not stop the merge")
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("merge branch left\n%s\nwant\n%s", after, before)
	}
	// Edits the user allowed to stay are still there after the merge is undone.
	r.write("notes.txt", "edited\n")
	before = checkoutState(t, r, r.dir)
	clean := false
	if err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main", RequireCleanTarget: &clean}); err == nil {
		t.Fatal("the hook did not stop the merge")
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("merge from base left\n%s\nwant\n%s", after, before)
	}
}

func TestFailedMergeDropsTheBranchItMade(t *testing.T) {
	r := newRemoteRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("app.txt", "feat side\n")
	r.commitAll("feat")
	r.gitIn(r.other, "checkout", "-q", "main")
	r.writeIn(r.other, "app.txt", "their side\n")
	r.gitIn(r.other, "commit", "-q", "-am", "theirs")
	r.gitIn(r.other, "push", "-q", "origin", "main:release")
	r.git("fetch", "-q", "origin")
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "release"}); checkoutCode(err) != protocol.CheckoutErrMergeConflict {
		t.Fatalf("merge = %v, want a conflict", err)
	}
	if r.svc.LocalBranchExists(r.ctx, r.dir, "release") || r.svc.CurrentBranch(r.ctx, r.dir) != "feat" {
		t.Fatalf("the failed merge left %q", r.git("branch"))
	}
}

func TestSquashWithNothingToMerge(t *testing.T) {
	r := divergedRepo(t, "feat", false)
	squash := protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: protocol.MergeMethodSquash}
	if _, err := r.svc.MergeToBase(r.ctx, squash); err != nil {
		t.Fatal(err)
	}
	before := checkoutState(t, r, r.dir)
	if _, err := r.svc.MergeToBase(r.ctx, squash); err == nil || err.Error() != "main already has every change of feat" {
		t.Fatalf("second squash = %v", err)
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
	}
}

func TestStashPopConflictNamesTheFiles(t *testing.T) {
	r := newTestRepo(t)
	r.write("app.txt", "stashed\n")
	if _, err := r.svc.Stash(r.ctx, r.dir, "push", ""); err != nil {
		t.Fatal(err)
	}
	r.write("app.txt", "committed\n")
	r.commitAll("other edit")
	_, err := r.svc.Stash(r.ctx, r.dir, "pop", "")
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrMergeConflict || len(ce.ConflictFiles) != 1 || ce.ConflictFiles[0] != "app.txt" || !strings.Contains(ce.Message, "kept") {
		t.Fatalf("stash pop = %+v", err)
	}
	if r.git("stash", "list") == "" {
		t.Fatal("the stash entry is gone")
	}
}

// TestBranchNamedLikeATag gives both branches of a merge a tag of the same name on an older commit, which git resolves first.
func TestBranchNamedLikeATag(t *testing.T) {
	for _, strategy := range []string{protocol.MergeMethodMerge, protocol.MergeMethodSquash} {
		r := divergedRepo(t, "feat", false)
		r.git("tag", "feat", "main~1")
		r.git("tag", "main", "main~1")
		if got := r.svc.CurrentBranch(r.ctx, r.dir); got != "feat" {
			t.Fatalf("current branch = %q", got)
		}
		if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: strategy}); err != nil {
			t.Fatal(err)
		}
		if got := r.git("symbolic-ref", "HEAD"); got != "refs/heads/feat" {
			t.Fatalf("%s left the checkout on %s", strategy, got)
		}
		if got := r.git("show", "refs/heads/main:feat.txt"); got != "feat" {
			t.Fatalf("%s put feat.txt = %q on main", strategy, got)
		}
	}

	r := divergedRepo(t, "feat", false)
	r.git("tag", "main", "main~1")
	if err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	if !r.svc.IsAncestor(r.ctx, r.dir, "refs/heads/main", "HEAD") {
		t.Fatal("merge from base did not merge the branch main")
	}

	r = divergedRepo(t, "feat", false)
	r.git("tag", "feat", "main~1")
	r.git("checkout", "-q", "main")
	if _, err := r.svc.MergeBranch(r.ctx, r.dir, "feat"); err != nil {
		t.Fatal(err)
	}
	if !r.svc.IsAncestor(r.ctx, r.dir, "refs/heads/feat", "HEAD") {
		t.Fatal("merge branch did not merge the branch feat")
	}

	dir := filepath.Join(r.root, "wt")
	if _, err := r.svc.AddWorktree(r.ctx, r.dir, "next", "feat", dir); err != nil {
		t.Fatal(err)
	}
	if got, want := r.gitIn(dir, "rev-parse", "HEAD"), r.git("rev-parse", "refs/heads/feat"); got != want {
		t.Fatalf("the worktree starts at %s, want the branch feat at %s", got, want)
	}
}

// Without a tag in the way, the commit message names the branch as before.
func TestMergeMessageNamesTheBranch(t *testing.T) {
	r := divergedRepo(t, "feat", false)
	if err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	if got := r.git("log", "-1", "--format=%s"); got != "Merge branch 'main' into feat" {
		t.Fatalf("merge commit = %q", got)
	}
}

func TestMergeBranchNeedsABranchCheckedOut(t *testing.T) {
	r := divergedRepo(t, "feat", false)
	r.git("checkout", "-q", "--detach", "main")
	before := checkoutState(t, r, r.dir)
	if _, err := r.svc.MergeBranch(r.ctx, r.dir, "feat"); err == nil || !strings.Contains(err.Error(), "no branch checked out") {
		t.Fatalf("merge into a detached HEAD = %v, want it refused", err)
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
	}
}

// git switches the branch before it runs the hook, and then fails with it.
func TestMergeToBaseReturnsAfterAFailedCheckoutHook(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hooks are shell scripts")
	}
	r := divergedRepo(t, "feat", false)
	installHook(t, r.dir, "post-checkout", "echo 'no lfs' >&2\nexit 1\n")
	before := checkoutState(t, r, r.dir)
	_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
	if err == nil || !strings.Contains(err.Error(), "nothing was merged") || !strings.Contains(err.Error(), "no lfs") {
		t.Fatalf("merge = %v", err)
	}
	if after := checkoutState(t, r, r.dir); after != before {
		t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
	}

	// Only origin has the base, so the checkout makes the local branch, and a tag has its name.
	remote := newRemoteRepo(t)
	remote.git("checkout", "-q", "-b", "feat")
	remote.write("feat.txt", "feat\n")
	remote.commitAll("feat")
	remote.pushFromOther("release", "release.txt")
	remote.git("fetch", "-q", "origin")
	remote.git("tag", "release", "main")
	hook := filepath.Join(remote.dir, ".git", "hooks", "post-checkout")
	installHook(t, remote.dir, "post-checkout", "exit 1\n")
	before = checkoutState(t, remote.testRepo, remote.dir)
	req := protocol.MergeToBaseRequest{Cwd: remote.dir, BaseRef: "release"}
	if _, err := remote.svc.MergeToBase(remote.ctx, req); err == nil {
		t.Fatal("the hook did not stop the merge")
	}
	if after := checkoutState(t, remote.testRepo, remote.dir); after != before {
		t.Fatalf("the checkout changed from\n%s\nto\n%s", before, after)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.svc.MergeToBase(remote.ctx, req); err != nil {
		t.Fatal(err)
	}
	if got := remote.git("symbolic-ref", "HEAD"); got != "refs/heads/feat" {
		t.Fatalf("the checkout is on %s", got)
	}
	if files := remote.git("ls-tree", "--name-only", "refs/heads/release"); !strings.Contains(files, "feat.txt") || !strings.Contains(files, "release.txt") {
		t.Fatalf("release has %q", files)
	}
}

func TestMergeRefusedByAHookSaysSo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hooks are shell scripts")
	}
	for _, c := range []struct{ script, want string }{
		{"exit 1\n", "a commit hook refused the merge, which was undone"},
		{"echo 'not today' >&2\nexit 1\n", "a commit hook refused the merge, which was undone: not today"},
	} {
		r := divergedRepo(t, "feat", false)
		installHook(t, r.dir, "pre-merge-commit", c.script)
		installHook(t, r.dir, "pre-commit", c.script)
		for name, merge := range map[string]func() error{
			"merge": func() error {
				_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
				return err
			},
			"squash": func() error {
				_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: protocol.MergeMethodSquash})
				return err
			},
			"merge from base": func() error {
				return r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main"})
			},
			"merge branch": func() error {
				_, err := r.svc.MergeBranch(r.ctx, r.dir, "main")
				return err
			},
		} {
			if err := merge(); err == nil || err.Error() != c.want {
				t.Errorf("%s = %v, want %q", name, err, c.want)
			}
		}
	}
}

// A hook that runs after the merge can use up the time git has, when the merge is already made.
func TestMergeMadeBeforeGitWasStoppedIsNotSomeoneElses(t *testing.T) {
	for name, c := range map[string]struct {
		command string
		merge   [][]string
	}{
		"merge":  {"merge", [][]string{{"merge", "-q", "--no-edit", "feat"}}},
		"squash": {"commit", [][]string{{"merge", "-q", "--squash", "feat"}, {"commit", "-q", "-m", "Squash"}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := divergedRepo(t, "feat", false)
			r.git("checkout", "-q", "main")
			head := r.git("rev-parse", "HEAD")
			for _, args := range c.merge {
				r.git(args...)
			}
			made := r.git("rev-parse", "HEAD")
			stopped := &gitCmdError{args: []string{c.command}, err: context.DeadlineExceeded}
			err := r.svc.undoMerge(r.ctx, r.dir, head, "refs/heads/feat", true, stopped, "")
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "the merge is done, as commit "+shortID(made)) || strings.Contains(err.Error(), "meanwhile") {
				t.Fatalf("error = %v", err)
			}
			if got := r.git("rev-parse", "HEAD"); got != made {
				t.Fatalf("HEAD moved to %s", got)
			}

			// A commit without the work of the other branch is not the merge.
			r.git("reset", "-q", "--hard", head)
			r.git("commit", "-q", "--allow-empty", "-m", "mine")
			r.write("other.txt", "staged\n")
			r.git("add", "other.txt")
			if r.svc.mergeMade(r.ctx, r.dir, head, "refs/heads/feat", c.command) {
				t.Fatal("someone else's commit counts as the merge")
			}
		})
	}
}
