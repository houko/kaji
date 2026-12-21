package state

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGitFailureFromError(t *testing.T) {
	cases := []struct {
		err  error
		want GitRecoveryKind
	}{
		{&protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: "Commit hook failed", Output: "lint failed"}, GitRecoveryCommit},
		{fmt.Errorf("commit: %w", &protocol.CheckoutError{Code: protocol.CheckoutErrPushRejected}), GitRecoveryPush},
		{&protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, ConflictFiles: []string{"a.go"}, Operation: protocol.GitOperationMerge}, GitRecoveryConflict},
		{&protocol.CheckoutError{Code: protocol.CheckoutErrNotAllowed}, ""},
		{errors.New("git push: could not resolve host"), ""},
	}
	for _, c := range cases {
		f := GitFailureFromError(c.err)
		if c.want == "" {
			if f != nil {
				t.Errorf("%v: got %+v, want no failure", c.err, f)
			}
			continue
		}
		if f == nil || f.Kind != c.want {
			t.Errorf("%v: got %+v, want %s", c.err, f, c.want)
		}
	}
	f := GitFailureFromError(&protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, ConflictFiles: []string{"a.go"}, Operation: protocol.GitOperationMerge})
	if f.Operation != protocol.GitOperationMerge || len(f.ConflictFiles) != 1 || f.Paused {
		t.Fatalf("conflict failure = %+v", f)
	}
}

func assertPrompt(t *testing.T, prompt string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(prompt, w) {
			t.Errorf("prompt lacks %q:\n%s", w, prompt)
		}
	}
	for _, a := range absent {
		if strings.Contains(prompt, a) {
			t.Errorf("prompt should not contain %q:\n%s", a, prompt)
		}
	}
}

func TestBuildGitRecoveryPromptCommit(t *testing.T) {
	f := GitFailure{Kind: GitRecoveryCommit, Cwd: "/repo", Branch: "feat/x", CommitMessage: "feat: add widget", Summary: "Lint failed during commit", Output: "eslint: 2 problems\n\"quoted\"", OutputTruncated: true}
	p := BuildGitRecoveryPrompt(f, "  keep the public API unchanged  ")
	assertPrompt(t, p, []string{
		"Fix the failed git commit in this worktree",
		`- Worktree: "/repo"`,
		`- Commit message the user attempted: "feat: add widget"`,
		"Do not bypass hooks with --no-verify.",
		`Failure output JSON string (last lines only): "eslint: 2 problems\n\"quoted\""`,
		"Additional user instruction for this fix:\nkeep the public API unchanged",
	}, []string{"REBASE_HEAD"})
	// The reply contract stays last, after the user's instruction.
	if !strings.HasSuffix(p, "\n\n"+gitRecoveryFixReply) || strings.Index(p, "Additional user instruction") > strings.Index(p, gitRecoveryFixReply) {
		t.Fatalf("reply contract is not last:\n%s", p)
	}
	if strings.Contains(BuildGitRecoveryPrompt(f, "   "), "Additional user instruction") {
		t.Fatal("a blank instruction must not add a section")
	}
}

func TestBuildGitRecoveryPromptPush(t *testing.T) {
	p := BuildGitRecoveryPrompt(GitFailure{Kind: GitRecoveryPush, Cwd: "/repo", Summary: "Push rejected", Output: "! [rejected] main -> main (fetch first)"}, "")
	assertPrompt(t, p, []string{
		"Fix the failed git push in this worktree",
		`- Branch: "current branch"`,
		"never force-push",
		`Failure output JSON string: "! [rejected] main -> main (fetch first)"`,
	}, []string{"last lines only", "Additional user instruction"})
}

func TestBuildGitRecoveryPromptPausedConflicts(t *testing.T) {
	cases := []struct {
		op      protocol.GitOperation
		want    []string
		absent  []string
		heading string
	}{
		{protocol.GitOperationRebase, []string{"git show --stat --patch REBASE_HEAD", "- Skip command: git rebase --skip", "Run git rebase --continue after resolving"}, []string{"CHERRY_PICK_HEAD"}, "Resolve the current rebase conflicts"},
		{protocol.GitOperationCherryPick, []string{"git show --stat --patch CHERRY_PICK_HEAD", "- Skip command: git cherry-pick --skip"}, []string{"REBASE_HEAD"}, "Resolve the current cherry-pick conflicts"},
		{protocol.GitOperationMerge, []string{"- Continue command: git merge --continue", "there is no skip step"}, []string{"Skip command", "REBASE_HEAD"}, "Resolve the current merge conflicts"},
		{"", []string{"the appropriate git --continue command for the active operation"}, []string{"Skip command"}, "Resolve the current git conflicts"},
	}
	for _, c := range cases {
		f := GitFailure{Kind: GitRecoveryConflict, Cwd: "/repo", Operation: c.op, ConflictFiles: []string{"a.go", "dir/b c.go"}, Paused: true}
		p := BuildGitRecoveryPrompt(f, "")
		assertPrompt(t, p, append(c.want, c.heading, "- Conflicted files (2):", `- "dir/b c.go"`, "index.lock", gitRecoveryConflictReply), c.absent)
	}
}

func TestBuildGitRecoveryPromptAbortedMerge(t *testing.T) {
	f := GitFailure{Kind: GitRecoveryConflict, Cwd: "/repo", Branch: "feat/x", BaseBranch: "main", Operation: protocol.GitOperationMerge, ConflictFiles: []string{"app.txt"}}
	p := BuildGitRecoveryPrompt(f, "prefer the base branch wording")
	assertPrompt(t, p, []string{
		`by merging "main" into this worktree`,
		"was aborted, so the worktree has no MERGE_HEAD yet",
		"Do not merge into the base branch itself.",
		`- "app.txt"`,
		"Additional user instruction for this fix:\nprefer the base branch wording",
	}, []string{"Resolve the current merge conflicts"})
	if !strings.HasSuffix(p, gitRecoveryConflictReply) {
		t.Fatalf("reply contract is not last:\n%s", p)
	}
}
