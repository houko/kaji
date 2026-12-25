//go:build !js

package git

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClassifyCommitOutput(t *testing.T) {
	cases := []struct {
		name      string
		output    string
		installed bool
		want      protocol.CheckoutErrorCode
		message   string
	}{
		{"installed hook output", "gofmt: main.go is not formatted", true, protocol.CheckoutErrCommitHookFailed, "Commit hook failed"},
		{"husky lint", "husky - pre-commit hook exited with code 1 (error)\n✖ eslint --fix found 2 problems", false, protocol.CheckoutErrCommitHookFailed, "Lint failed during commit"},
		{"pre-commit framework", "Check Yaml...............Failed\n- hook id: check-yaml\npre-commit: 1 hook failed", false, protocol.CheckoutErrCommitHookFailed, "Commit hook failed"},
		{"unknown failure without hook", "fatal: cannot do a partial commit during a merge.", false, "", ""},
		{"nothing staged", "On branch main\nnothing to commit, working tree clean", true, "", ""},
		{"identity", "Author identity unknown\n\n*** Please tell me who you are.", true, "", ""},
		{"index lock", "fatal: Unable to create '/repo/.git/index.lock': File exists.", true, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := classifyCommitOutput(tc.output, tc.installed)
			if tc.want == "" {
				if ce != nil {
					t.Fatalf("classified as %s, want unclassified", ce.Code)
				}
				return
			}
			if ce == nil || ce.Code != tc.want || ce.Message != tc.message {
				t.Fatalf("got %+v, want %s %q", ce, tc.want, tc.message)
			}
			if ce.Output != strings.TrimSpace(tc.output) {
				t.Fatalf("output = %q", ce.Output)
			}
		})
	}
}

func TestClassifyPushOutput(t *testing.T) {
	cases := []struct {
		name    string
		output  string
		want    protocol.CheckoutErrorCode
		message string
	}{
		{"non-fast-forward", "To github.com:acme/widgets.git\n ! [rejected]        main -> main (fetch first)\nerror: failed to push some refs to 'github.com:acme/widgets.git'\nhint: Updates were rejected because the remote contains work that you do not\nhint: have locally.", protocol.CheckoutErrPushRejected, "Push rejected: the remote branch has commits this branch does not have"},
		{"pre-push hook", "Running pre-push checks\ngo test ./... FAILED\nerror: failed to push some refs to 'origin'", protocol.CheckoutErrPushRejected, "Pre-push hook failed"},
		{"lefthook lint", "lefthook > pre-push\n  golangci-lint: 3 issues\nerror: failed to push some refs to 'origin'", protocol.CheckoutErrPushRejected, "Lint failed during push"},
		{"remote pre-receive", " ! [remote rejected] main -> main (pre-receive hook declined)\nerror: failed to push some refs to 'origin'", protocol.CheckoutErrPushRejected, "Push rejected by the remote"},
		{"authentication", "remote: Invalid username or password.\nfatal: Authentication failed for 'https://github.com/acme/widgets.git/'", "", ""},
		{"no remote", "fatal: No configured push destination.", "", ""},
		{"offline", "fatal: unable to access 'https://github.com/acme/widgets.git/': Could not resolve host: github.com", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := classifyPushOutput(tc.output)
			if tc.want == "" {
				if ce != nil {
					t.Fatalf("classified as %s, want unclassified", ce.Code)
				}
				return
			}
			if ce == nil || ce.Code != tc.want || ce.Message != tc.message {
				t.Fatalf("got %+v, want %s %q", ce, tc.want, tc.message)
			}
		})
	}
}

func TestClassifiedOutputKeepsTail(t *testing.T) {
	var b strings.Builder
	b.WriteString("husky - pre-commit hook failed\n")
	for i := range 500 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	ce := classifyCommitOutput(b.String(), false)
	if ce == nil || !ce.OutputTruncated {
		t.Fatalf("expected a truncated hook failure, got %+v", ce)
	}
	if !strings.HasSuffix(ce.Output, "line 499") || strings.Count(ce.Output, "\n") != checkLogTailLines-1 {
		t.Fatalf("output tail has %d lines, ends %q", strings.Count(ce.Output, "\n")+1, ce.Output[len(ce.Output)-10:])
	}
}

func installHook(t *testing.T, dir, name, script string) {
	t.Helper()
	p := filepath.Join(dir, ".git", "hooks", name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestCommitHookFailure(t *testing.T) {
	r := newTestRepo(t)
	installHook(t, r.dir, "pre-commit", "echo 'vet: app.txt:1: suspicious line'\nexit 1\n")
	r.write("app.txt", "changed\n")
	r.git("add", "app.txt")

	err := r.svc.Commit(r.ctx, r.dir, "feat: change app")
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrCommitHookFailed {
		t.Fatalf("expected COMMIT_HOOK_FAILED, got %v", err)
	}
	if !strings.Contains(ce.Output, "vet: app.txt:1: suspicious line") {
		t.Fatalf("hook output missing: %q", ce.Output)
	}

	// Without a hook, a failure git reports itself stays untyped.
	if err := os.Remove(filepath.Join(r.dir, ".git", "hooks", "pre-commit")); err != nil {
		t.Fatal(err)
	}
	r.git("reset", "-q")
	if err := r.svc.Commit(r.ctx, r.dir, "feat: nothing"); err == nil || checkoutCode(err) != "" {
		t.Fatalf("expected an untyped git error, got %v", err)
	}
}

func TestCommitHookFailureHonorsHooksPath(t *testing.T) {
	r := newTestRepo(t)
	hooks := filepath.Join(r.dir, ".githooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "commit-msg"), []byte("#!/bin/sh\necho 'subject must follow conventional commits'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.git("config", "core.hooksPath", ".githooks")
	r.write("app.txt", "changed\n")
	r.git("add", "app.txt")
	if code := checkoutCode(r.svc.Commit(r.ctx, r.dir, "change app")); code != protocol.CheckoutErrCommitHookFailed {
		t.Fatalf("code = %q", code)
	}
}

func TestPushRejected(t *testing.T) {
	// A git with translations reports the failures in the user's language unless it is told otherwise.
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("LANGUAGE", "zh_CN")
	r := newTestRepo(t)
	remote := filepath.Join(r.root, "remote.git")
	r.gitIn(r.root, "init", "--bare", "-b", "main", remote)
	r.git("remote", "add", "origin", remote)
	r.git("push", "-u", "origin", "main")

	// Another clone moves the remote ahead, so this push is a non-fast-forward.
	other := filepath.Join(r.root, "other")
	r.gitIn(r.root, "clone", "-q", remote, other)
	r.gitIn(other, "config", "user.email", "test@kaji.dev")
	r.gitIn(other, "config", "user.name", "Kaji Test")
	r.writeIn(other, "remote.txt", "remote\n")
	r.gitIn(other, "add", "-A")
	r.gitIn(other, "commit", "-m", "remote change")
	r.gitIn(other, "push", "origin", "main")

	r.write("local.txt", "local\n")
	r.commitAll("local change")
	err := r.svc.Push(r.ctx, r.dir)
	var ce *protocol.CheckoutError
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrPushRejected {
		t.Fatalf("expected PUSH_REJECTED, got %v", err)
	}
	if !strings.Contains(ce.Output, "rejected") {
		t.Fatalf("push output missing: %q", ce.Output)
	}

	// A failing pre-push hook is a rejection too.
	r.git("pull", "-q", "--no-rebase", "origin", "main")
	installHook(t, r.dir, "pre-push", "echo 'tests failed'\nexit 1\n")
	err = r.svc.Push(r.ctx, r.dir)
	if !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrPushRejected || !strings.Contains(ce.Output, "tests failed") {
		t.Fatalf("expected a pre-push rejection, got %v", err)
	}
}

func TestPausedOperationConflicts(t *testing.T) {
	r := newTestRepo(t)
	r.git("checkout", "-b", "feat/c")
	r.write("app.txt", "feature side\n")
	r.commitAll("feat: change app")
	r.git("checkout", "main")
	r.write("app.txt", "main side\n")
	r.commitAll("chore: change app on main")
	r.git("checkout", "feat/c")

	assertState := func(want protocol.GitOperation) {
		t.Helper()
		st := r.svc.Status(r.ctx, r.dir, "main")
		if st.Operation != want || len(st.ConflictFiles) != 1 || st.ConflictFiles[0] != "app.txt" {
			t.Fatalf("status operation %q conflicts %v, want %q [app.txt]", st.Operation, st.ConflictFiles, want)
		}
		// The conflict is the only change there is, and a cleanup must not take the worktree for a clean one.
		if cleanup := r.svc.WorktreeCleanupState(r.ctx, r.dir, "main"); !st.Dirty || !cleanup.Status.Dirty {
			t.Fatalf("during %s the checkout counts as clean: %+v", want, cleanup)
		}
		// Committing in the middle of it reports the conflict and the operation.
		var ce *protocol.CheckoutError
		if err := r.svc.Commit(r.ctx, r.dir, "wip"); !errors.As(err, &ce) || ce.Code != protocol.CheckoutErrMergeConflict || ce.Operation != want {
			t.Fatalf("commit during %s = %v", want, err)
		}
	}

	if _, err := runGit(r.ctx, r.dir, "rebase", "main"); err == nil {
		t.Fatal("rebase should stop on the conflict")
	}
	assertState(protocol.GitOperationRebase)
	r.git("rebase", "--abort")

	if _, err := runGit(r.ctx, r.dir, "merge", "main"); err == nil {
		t.Fatal("merge should stop on the conflict")
	}
	assertState(protocol.GitOperationMerge)
	r.git("merge", "--abort")

	if _, err := runGit(r.ctx, r.dir, "cherry-pick", "main"); err == nil {
		t.Fatal("cherry-pick should stop on the conflict")
	}
	assertState(protocol.GitOperationCherryPick)
	r.git("cherry-pick", "--abort")

	if st := r.svc.Status(r.ctx, r.dir, "main"); st.Operation != "" || len(st.ConflictFiles) != 0 {
		t.Fatalf("clean checkout reports %q %v", st.Operation, st.ConflictFiles)
	}
}

// A cleanup deletes a worktree that has no changes, so one whose changes git cannot list must not look like it.
func TestCleanupDoesNotTrustAFailedStatus(t *testing.T) {
	r := newTestRepo(t)
	if st := r.svc.WorktreeCleanupState(r.ctx, r.dir, "main"); !st.Known || st.Status.Dirty {
		t.Fatalf("a clean checkout reads %+v", st)
	}
	r.write("app.txt", "not committed\n")
	if err := os.WriteFile(filepath.Join(r.dir, ".git", "index"), []byte("damaged"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.WorktreeCleanupState(r.ctx, r.dir, "main"); st.Known {
		t.Fatalf("git status fails, and the cleanup reads %+v", st)
	}
}
