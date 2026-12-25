//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Commit and push failure classification, ported from Orca's source-control recovery (source-control-commit-failure.ts, source-control-push-failure.ts): the failures a session can fix carry git's output so the client can hand them over.

// commitHooks are the hooks `git commit -m` runs that can stop it.
var commitHooks = []string{"pre-commit", "prepare-commit-msg", "commit-msg"}

var (
	// gitOwnCommitFailureRe matches commit failures git reports itself, which no hook caused.
	gitOwnCommitFailureRe = regexp.MustCompile(`(?i)nothing to commit|nothing added to commit|no changes added to commit|please tell me who you are|unable to auto-detect email|index\.lock|unmerged files|you have unmerged paths|aborting commit due to empty commit message|not a git repository`)
	// commitHookOutputRe matches hook runners and hook names in commit output (Orca's HOOK_PATTERN), for hooks git cannot see in the hooks directory.
	commitHookOutputRe = regexp.MustCompile(`(?i)\b(?:pre-commit|precommit|commit-msg|prepare-commit-msg|husky|lint-staged|lefthook)\b`)
	// pushUnreachableRe matches push failures that are about reaching or authenticating with the remote, which a session cannot fix in the worktree (Orca's REMOTE_PUSH_EXCLUSION_PATTERN, narrowed to connectivity).
	pushUnreachableRe = regexp.MustCompile(`(?i)authentication failed|repository not found|could not read from remote repository|does not appear to be a git repository|unable to access|could not resolve host|network is unreachable|connection timed out|failed to connect|rpc failed|remote end hung up|no configured push destination|permission denied \(publickey`)
	// pushRejectedRe matches a rejected push: refs the remote refused, a remote pre-receive hook, or a local pre-push hook.
	pushRejectedRe = regexp.MustCompile(`(?i)\[rejected\]|\[remote rejected\]|updates were rejected|non-fast-forward|fetch first|hook declined|pre-push|failed to push some refs`)
	pushHookRe     = regexp.MustCompile(`(?i)\b(?:pre-push|prepush|husky|lefthook)\b|hook declined to push`)
	lintOutputRe   = regexp.MustCompile(`(?i)\b(?:eslint|oxlint|lint-staged|golangci-lint|lint)\b`)
	behindRemoteRe = regexp.MustCompile(`(?i)non-fast-forward|fetch first|tip of your current branch is behind|remote ref updated since checkout`)
)

// commitFailure classifies a failed `git commit`: unmerged paths become MERGE_CONFLICT with the paused operation, a failure a commit hook caused becomes COMMIT_HOOK_FAILED with the output tail, and anything else keeps what git said.
func (s *Service) commitFailure(ctx context.Context, cwd string, err error) error {
	var ge *gitCmdError
	if !errors.As(err, &ge) {
		return err
	}
	if op, files := s.conflictState(ctx, cwd); len(files) > 0 {
		return &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: "Committing is not possible because you have unmerged files", ConflictFiles: files, Operation: op}
	}
	if ce := classifyCommitOutput(ge.output(), s.hasCommitHook(ctx, cwd)); ce != nil {
		return ce
	}
	return err
}

// classifyCommitOutput returns COMMIT_HOOK_FAILED when the output of a failed commit came from a hook: a commit hook is installed or the output names a hook runner, and git did not report a failure of its own.
func classifyCommitOutput(output string, hookInstalled bool) *protocol.CheckoutError {
	output = strings.TrimSpace(output)
	if gitOwnCommitFailureRe.MatchString(output) {
		return nil
	}
	if !hookInstalled && !commitHookOutputRe.MatchString(output) {
		return nil
	}
	msg := "Commit hook failed"
	if lintOutputRe.MatchString(output) {
		msg = "Lint failed during commit"
	}
	tail, truncated := tailLog(output)
	return &protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: msg, Output: tail, OutputTruncated: truncated}
}

// pushFailure turns a rejected push into PUSH_REJECTED with the output tail; connectivity and authentication failures are returned unchanged.
func pushFailure(err error) error {
	var ge *gitCmdError
	if !errors.As(err, &ge) {
		return err
	}
	if ce := classifyPushOutput(ge.output()); ce != nil {
		return ce
	}
	return err
}

const behindRemoteMessage = "Push rejected: the remote branch has commits this branch does not have"

func classifyPushOutput(output string) *protocol.CheckoutError {
	output = strings.TrimSpace(output)
	if pushUnreachableRe.MatchString(output) || !pushRejectedRe.MatchString(output) {
		return nil
	}
	msg := "Push rejected by the remote"
	switch {
	case pushHookRe.MatchString(output) && lintOutputRe.MatchString(output):
		msg = "Lint failed during push"
	case pushHookRe.MatchString(output):
		msg = "Pre-push hook failed"
	case behindRemoteRe.MatchString(output):
		msg = behindRemoteMessage
	}
	tail, truncated := tailLog(output)
	return &protocol.CheckoutError{Code: protocol.CheckoutErrPushRejected, Message: msg, Output: tail, OutputTruncated: truncated}
}

// hasCommitHook reports whether an executable commit hook is installed; git resolves the hook paths, core.hooksPath included.
func (s *Service) hasCommitHook(ctx context.Context, cwd string) bool {
	args := []string{"rev-parse"}
	for _, h := range commitHooks {
		args = append(args, "--git-path", "hooks/"+h)
	}
	for _, p := range gitPaths(ctx, cwd, args) {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return true
		}
	}
	return false
}

// conflictState reports the unmerged paths of cwd and the operation that left them: merge (MERGE_HEAD), rebase (rebase-merge or rebase-apply) or cherry-pick (CHERRY_PICK_HEAD).
func (s *Service) conflictState(ctx context.Context, cwd string) (protocol.GitOperation, []string) {
	files := unmergedFiles(ctx, cwd)
	if len(files) == 0 {
		return "", nil
	}
	return s.pausedOperation(ctx, cwd), files
}

// unmergedFiles lists the files of cwd with unresolved conflicts, relative to the repository root.
func unmergedFiles(ctx context.Context, cwd string) []string {
	files := nulList(runGitOut(ctx, cwd, "diff", "--name-only", "--diff-filter=U", "-z"))
	sort.Strings(files)
	return files
}

// nulList splits the output of a git command run with -z, which prints names as they are; without it git quotes and escapes unusual ones.
func nulList(out string) []string {
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
}

// unfinishedOperation names the merge, rebase, cherry-pick or revert that waits in cwd to be finished or aborted, or is "" when there is none.
func unfinishedOperation(ctx context.Context, cwd string) (string, error) {
	markers := []struct{ file, name string }{
		{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"}, {"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"sequencer", "cherry-pick or revert"},
	}
	args := []string{"rev-parse"}
	for _, m := range markers {
		args = append(args, "--git-path", m.file)
	}
	paths := gitPaths(ctx, cwd, args)
	if len(paths) != len(markers) {
		return "", fmt.Errorf("cannot tell whether a merge is in progress in %s", cwd)
	}
	for i, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return markers[i].name, nil
		}
	}
	// A squash merge or a stash with conflicts leaves no marker.
	if len(unmergedFiles(ctx, cwd)) > 0 {
		return "merge with unresolved conflicts", nil
	}
	return "", nil
}

// pausedOperation names the history operation in progress in cwd, or "" when there is none.
func (s *Service) pausedOperation(ctx context.Context, cwd string) protocol.GitOperation {
	paths := gitPaths(ctx, cwd, []string{"rev-parse", "--git-path", "rebase-merge", "--git-path", "rebase-apply", "--git-path", "CHERRY_PICK_HEAD", "--git-path", "MERGE_HEAD"})
	if len(paths) != 4 {
		return ""
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	switch {
	case exists(paths[0]):
		return protocol.GitOperationRebase
	// rebase-apply is also git am's state directory; its "applying" marker tells the two apart.
	case exists(paths[1]) && !exists(filepath.Join(paths[1], "applying")):
		return protocol.GitOperationRebase
	case exists(paths[2]):
		return protocol.GitOperationCherryPick
	case exists(paths[3]):
		return protocol.GitOperationMerge
	}
	return ""
}

// gitPaths runs a `git rev-parse --git-path ...` command and returns the paths made absolute against cwd.
func gitPaths(ctx context.Context, cwd string, args []string) []string {
	out, err := runGit(ctx, cwd, args...)
	if err != nil {
		return nil
	}
	var paths []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if !filepath.IsAbs(l) {
			l = filepath.Join(cwd, l)
		}
		paths = append(paths, l)
	}
	return paths
}
