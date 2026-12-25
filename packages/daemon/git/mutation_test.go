//go:build !windows && !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// waitFor polls for the file name in the directory above the repository, which a hook or filter creates.
func (r *testRepo) waitFor(name string) {
	r.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(r.root, name)); err == nil {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("timed out waiting for %s", name)
		}
	}
}

// filter makes git run script on the content of *.slow files, when it reads them (clean) or writes them (smudge).
func (r *testRepo) filter(kind, script string) {
	r.t.Helper()
	path := filepath.Join(r.root, kind+".sh")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		r.t.Fatal(err)
	}
	r.git("config", "filter.wait."+kind, "sh '"+path+"'")
}

func (r *testRepo) read(rel string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, rel))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestStoppedGitLeavesNoLock(t *testing.T) {
	r := newTestRepo(t)
	r.write(".gitattributes", "*.slow filter=wait\n")
	r.commitAll("attributes")
	r.filter("clean", "touch '"+r.root+"/started'\nsleep 60\n")
	r.write("a.slow", "text\n")
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	start, done := time.Now(), make(chan error, 1)
	go func() {
		_, err := runGit(ctx, r.dir, "add", "-A")
		done <- err
	}()
	r.waitFor("started")
	if _, err := os.Stat(filepath.Join(r.dir, ".git", "index.lock")); err != nil {
		t.Fatalf("git does not hold the lock the test is about: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped git = %v", err)
	}
	if took := time.Since(start); took > 40*time.Second {
		t.Fatalf("it took %s to stop", took)
	}
	r.git("config", "--unset", "filter.wait.clean")
	if err := r.svc.Stage(r.ctx, r.dir, nil); err != nil {
		t.Fatalf("the next command failed: %v", err)
	}
}

func TestGitThatRunsOutOfTimeSaysSo(t *testing.T) {
	r := newTestRepo(t)
	r.git("config", "alias.wait", "!echo busy >&2; sleep 60")
	setDuration(t, &gitTimeout, 2*time.Second)
	if _, err := runGit(r.ctx, r.dir, "wait"); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "took too long and was stopped: busy") {
		t.Fatalf("error = %v", err)
	}
}

// Readers share one read of git, which goes on without the deadline of any of them, so it has to tell by itself that a count was stopped.
func TestReadStatusSaysThatCountingLinesWasCutOff(t *testing.T) {
	r := newTestRepo(t)
	r.write("notes.txt", "one\n")
	r.git("add", "-A")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\ncase \"$*\" in *--numstat*) exec sleep 60;; esac\nexec '"+real+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	setDuration(t, &gitTimeout, 5*time.Second)
	if st, err := r.svc.ReadStatus(r.ctx, r.dir, "main"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("status with %d added lines, error %v", st.Additions, err)
	}
}

// A hook that starts a build daemon or watcher leaves it holding git's output.
func TestGitDoesNotWaitForWhatAHookLeftRunning(t *testing.T) {
	setDuration(t, &gitGrace, 200*time.Millisecond)
	start := time.Now()
	r := divergedRepo(t, "feat", false)
	installHook(t, r.dir, "post-commit", "sleep 60 &\n")
	r.write("app.txt", "more\n")
	r.git("add", "-A")
	if err := r.svc.Commit(r.ctx, r.dir, "with a watcher"); err != nil {
		t.Fatal(err)
	}
	if got := r.git("log", "-1", "--format=%s"); got != "with a watcher" {
		t.Fatalf("last commit = %q", got)
	}
	installHook(t, r.dir, "post-checkout", "sleep 60 &\n")
	if _, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"}); err != nil {
		t.Fatal(err)
	}
	if got := r.svc.CurrentBranch(r.ctx, r.dir); got != "feat" {
		t.Fatalf("the merge left the checkout on %q", got)
	}
	if took := time.Since(start); took > 50*time.Second {
		t.Fatalf("it waited %s", took)
	}
}

// TestChangeGoesOnWithoutItsClient ends the context, as the end of a connection does, in the middle of a change.
func TestChangeGoesOnWithoutItsClient(t *testing.T) {
	setup := func(t *testing.T) (r *testRepo, wait string) {
		r = divergedRepo(t, "feat", false)
		r.write(".gitattributes", "*.slow filter=wait\n")
		r.commitAll("attributes")
		return r, "touch '" + r.root + "/started'\nwhile [ ! -e '" + r.root + "/go' ]; do sleep 0.05; done\n"
	}
	var rewritten protocol.Restack
	for name, c := range map[string]struct {
		prepare func(r *testRepo, wait string)
		run     func(ctx context.Context, r *testRepo) error
		check   func(r *testRepo) bool
	}{
		"merge": {
			func(r *testRepo, wait string) { installHook(r.t, r.dir, "pre-merge-commit", wait) },
			func(ctx context.Context, r *testRepo) error {
				_, err := r.svc.MergeToBase(ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
				return err
			},
			func(r *testRepo) bool {
				return r.svc.CurrentBranch(r.ctx, r.dir) == "feat" && r.svc.IsAncestor(r.ctx, r.dir, "feat", "main")
			},
		},
		"switch": {
			func(r *testRepo, wait string) { installHook(r.t, r.dir, "post-checkout", wait) },
			func(ctx context.Context, r *testRepo) error { return r.svc.SwitchBranch(ctx, r.dir, "main", false) },
			func(r *testRepo) bool { return r.svc.CurrentBranch(r.ctx, r.dir) == "main" },
		},
		"rename": {
			func(r *testRepo, wait string) { installHook(r.t, r.dir, "reference-transaction", wait) },
			func(ctx context.Context, r *testRepo) error {
				got, err := r.svc.RenameBranch(ctx, r.dir, "renamed")
				if err == nil && got != "renamed" {
					err = fmt.Errorf("the branch is now %q", got)
				}
				return err
			},
			func(r *testRepo) bool {
				return r.svc.CurrentBranch(r.ctx, r.dir) == "renamed" && r.git("log", "-1", "--format=%s") == "attributes"
			},
		},
		"rename to a generated name": {
			func(r *testRepo, wait string) { installHook(r.t, r.dir, "reference-transaction", wait) },
			func(ctx context.Context, r *testRepo) error { return r.svc.RenameCurrentBranch(ctx, r.dir, "renamed") },
			func(r *testRepo) bool {
				return r.svc.CurrentBranch(r.ctx, r.dir) == "renamed" && r.git("log", "-1", "--format=%s") == "attributes"
			},
		},
		"restack reset": {
			func(r *testRepo, wait string) {
				r.write("a.slow", "old\n")
				r.commitAll("slow")
				rs, err := r.svc.PrepareRestack(r.ctx, r.dir, "main", time.Now())
				if err != nil {
					r.t.Fatal(err)
				}
				r.write("a.slow", "rewritten\n")
				r.commitAll("rewrite")
				if rewritten, err = r.svc.VerifyRestack(r.ctx, rs); err != nil {
					r.t.Fatal(err)
				}
				r.filter("smudge", wait+"cat\n")
			},
			func(ctx context.Context, r *testRepo) error { return r.svc.ResetRestack(ctx, rewritten) },
			func(r *testRepo) bool {
				return r.read("a.slow") == "old\n" && r.git("rev-parse", "HEAD") == rewritten.OldHead
			},
		},
		"stage": {
			func(r *testRepo, wait string) { r.write("a.slow", "text\n"); r.filter("clean", wait+"cat\n") },
			func(ctx context.Context, r *testRepo) error { return r.svc.Stage(ctx, r.dir, nil) },
			func(r *testRepo) bool { return r.git("diff", "--cached", "--name-only") == "a.slow" },
		},
		"stash": {
			func(r *testRepo, wait string) { r.write("a.slow", "text\n"); r.filter("clean", wait+"cat\n") },
			func(ctx context.Context, r *testRepo) error {
				_, err := r.svc.Stash(ctx, r.dir, "push", "")
				return err
			},
			func(r *testRepo) bool {
				return r.git("status", "--porcelain") == "" && strings.Contains(r.git("stash", "list"), "feat")
			},
		},
		"restore": {
			func(r *testRepo, wait string) {
				r.write("a.slow", "kept\n")
				r.commitAll("slow")
				if _, err := PinSnapshot(r.ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start"); err != nil {
					r.t.Fatal(err)
				}
				r.write("a.slow", "edited since\n")
				r.filter("smudge", wait+"cat\n")
			},
			func(ctx context.Context, r *testRepo) error {
				return RestoreSnapshot(ctx, r.dir, "refs/kaji/checkpoints/a1/t1/start")
			},
			func(r *testRepo) bool { return r.read("a.slow") == "kept\n" },
		},
		"remove worktree": {
			func(r *testRepo, wait string) {
				r.write("a.slow", "text\n")
				r.commitAll("slow")
				wt := filepath.Join(r.root, "wt")
				r.git("worktree", "add", "-q", "-b", "side", wt)
				r.filter("clean", wait+"cat\n")
				// Another time makes git read the file to see whether it changed.
				if err := os.Chtimes(filepath.Join(wt, "a.slow"), time.Unix(1e9, 0), time.Unix(1e9, 0)); err != nil {
					r.t.Fatal(err)
				}
			},
			func(ctx context.Context, r *testRepo) error {
				return r.svc.RemoveWorktree(ctx, r.dir, filepath.Join(r.root, "wt"), false)
			},
			func(r *testRepo) bool {
				_, err := os.Stat(filepath.Join(r.root, "wt"))
				return errors.Is(err, os.ErrNotExist) && strings.Count(r.git("worktree", "list", "--porcelain"), "worktree ") == 1
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, wait := setup(t)
			c.prepare(r, wait)
			ctx, cancel := context.WithCancel(r.ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- c.run(ctx, r) }()
			r.waitFor("started")
			cancel()
			if err := os.WriteFile(filepath.Join(r.root, "go"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !c.check(r) {
				t.Fatalf("left half done:\n%s", checkoutState(t, r, r.dir))
			}
			if got := r.git("status", "--porcelain"); name != "stage" && got != "" {
				t.Fatalf("status = %q", got)
			}
		})
	}
}

var mergeUndoRefRe = regexp.MustCompile(`refs/kaji/merge-undo/\d+`)

// TestUndoneMergeKeepsWhatWasSavedMeanwhile lets the hook that fails make the edits a person can make while it runs.
func TestUndoneMergeKeepsWhatWasSavedMeanwhile(t *testing.T) {
	const edits = `
echo mine >> feat.txt
echo mine >> app.txt
git add app.txt
echo mine >> notes.txt
echo mine >> other.txt
git add other.txt
echo mine > new.txt
git add new.txt
exit 1
`
	for _, strategy := range []string{protocol.MergeMethodMerge, protocol.MergeMethodSquash} {
		for _, elsewhere := range []bool{false, true} {
			r := divergedRepo(t, "feat", false)
			base := r.dir
			if elsewhere {
				base = filepath.Join(r.root, "main")
				r.git("worktree", "add", "-q", base, "main")
			}
			installHook(t, r.dir, "pre-merge-commit", edits)
			installHook(t, r.dir, "pre-commit", edits)
			head := r.git("rev-parse", "main")
			_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main", Strategy: strategy})
			if err == nil {
				t.Fatal("the hook did not stop the merge")
			}
			ref := mergeUndoRefRe.FindString(err.Error())
			if ref == "" || !strings.Contains(err.Error(), "what app.txt, feat.txt held by then") {
				t.Fatalf("%s: the error does not say where the edits are: %v", strategy, err)
			}
			for spec, want := range map[string]string{ref + ":feat.txt": "feat\nmine", ref + ":app.txt": "feat side\nmine", ref + "^": head} {
				got := r.git("rev-parse", spec)
				if strings.Contains(spec, ":") {
					got = r.git("show", spec)
				}
				if got != want {
					t.Errorf("%s: %s = %q, want %q", strategy, spec, got, want)
				}
			}
			if got := r.git("rev-parse", "main"); got != head {
				t.Fatalf("%s moved main", strategy)
			}
			if !elsewhere {
				// other.txt is not on feat, so git keeps the checkout on main rather than lose the edit.
				if got := r.svc.CurrentBranch(r.ctx, base); got != "main" || !strings.Contains(err.Error(), "is still on main") {
					t.Fatalf("%s left the checkout on %q: %v", strategy, got, err)
				}
			}
			if got := r.gitIn(base, "status", "--porcelain"); got != "M notes.txt\n M other.txt\n?? new.txt" {
				t.Fatalf("%s left %q", strategy, got)
			}
			for name, want := range map[string]string{"notes.txt": "notes\nmine\n", "other.txt": "other\nmine\n", "new.txt": "mine\n", "app.txt": "one\ntwo\nthree\n"} {
				if got, _ := os.ReadFile(filepath.Join(base, name)); string(got) != want {
					t.Errorf("%s: %s = %q, want %q", strategy, name, got, want)
				}
			}
		}
	}

	// Edits that were there before the merge, which merge from base can allow.
	r := divergedRepo(t, "feat", false)
	r.write("notes.txt", "before\n")
	installHook(t, r.dir, "pre-merge-commit", "echo mine >> other.txt\nexit 1\n")
	dirty := false
	err := r.svc.MergeFromBase(r.ctx, protocol.MergeFromBaseRequest{Cwd: r.dir, BaseRef: "main", RequireCleanTarget: &dirty})
	if err == nil {
		t.Fatal("the hook did not stop the merge")
	}
	if got := r.git("show", mergeUndoRefRe.FindString(err.Error())+":other.txt"); got != "other\nmine" {
		t.Fatalf("kept %q: %v", got, err)
	}
	if got := r.git("status", "--porcelain"); got != "M notes.txt" || r.read("notes.txt") != "before\n" {
		t.Fatalf("status = %q", got)
	}
}

func TestUndoneMergeKeepsACommitMadeMeanwhile(t *testing.T) {
	r := divergedRepo(t, "feat", false)
	r.git("checkout", "-q", "main")
	installHook(t, r.dir, "pre-merge-commit", "git commit -q --no-verify -m mine\nexit 1\n")
	_, err := r.svc.MergeBranch(r.ctx, r.dir, "feat")
	if err == nil || !strings.Contains(err.Error(), "meanwhile, stays") || strings.Contains(err.Error(), "undone") {
		t.Fatalf("merge = %v", err)
	}
	if got := r.git("log", "-1", "--format=%s"); got != "mine" {
		t.Fatalf("the last commit is %q", got)
	}
	if op, err := unfinishedOperation(r.ctx, r.dir); op != "" || err != nil {
		t.Fatalf("a %s is still open, %v", op, err)
	}
}

// TestMergeStoppedHalfway has git run out of time while it writes the files of the other branch, before it writes its index.
func TestMergeStoppedHalfway(t *testing.T) {
	for _, stage := range []string{"checkout", "merge"} {
		t.Run(stage, func(t *testing.T) {
			r := newTestRepo(t)
			r.write(".gitattributes", "*.slow filter=wait\n")
			r.write("z.slow", "one\n")
			r.commitAll("files")
			r.git("checkout", "-q", "-b", "feat")
			r.write("app.txt", "feat\n")
			r.write("z.slow", "feat\n")
			r.commitAll("feat")
			if stage == "merge" {
				r.git("checkout", "-q", "main")
			}
			before := checkoutState(t, r, r.dir)
			// Only the first file it is asked for takes long.
			r.filter("smudge", "if [ ! -e '"+r.root+"/started' ]; then touch '"+r.root+"/started'; sleep 60; fi\ncat\n")
			setDuration(t, &mutationTimeout, 5*time.Second)
			var err error
			if stage == "merge" {
				_, err = r.svc.MergeBranch(r.ctx, r.dir, "feat")
			} else {
				_, err = r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
			}
			if err == nil || !strings.Contains(err.Error(), "took too long and was stopped") || !strings.Contains(err.Error(), "while it wrote files") {
				t.Fatalf("%s = %v", stage, err)
			}
			if after := checkoutState(t, r, r.dir); after != before {
				t.Fatalf("%s left\n%s\nwant\n%s\n%v", stage, after, before, err)
			}
		})
	}
}

// TestFailedMergeIntoABranchOnlyOnOrigin fails merges into a base branch that the merge itself made from origin's.
func TestFailedMergeIntoABranchOnlyOnOrigin(t *testing.T) {
	r := divergedRepo(t, "feat", false)
	r.git("remote", "add", "origin", filepath.Join(r.root, "origin.git"))
	r.git("update-ref", "refs/remotes/origin/main", "main")
	r.git("branch", "-D", "main")
	merge := func(hook string) error {
		installHook(t, r.dir, "pre-merge-commit", hook)
		_, err := r.svc.MergeToBase(r.ctx, protocol.MergeToBaseRequest{Cwd: r.dir, BaseRef: "main"})
		if got := r.svc.CurrentBranch(r.ctx, r.dir); err == nil || got != "feat" {
			t.Fatalf("merge = %v, on %q", err, got)
		}
		return err
	}
	merge("exit 1\n")
	if r.svc.LocalBranchExists(r.ctx, r.dir, "main") {
		t.Fatal("the failed merge left the branch it made")
	}
	if err := merge("git commit -q --no-verify -m mine\nexit 1\n"); !strings.Contains(err.Error(), "meanwhile, stays") {
		t.Fatalf("merge = %v", err)
	}
	if got := r.git("log", "-1", "--format=%s", "refs/heads/main"); got != "mine" {
		t.Fatalf("main is at %q", got)
	}
}
