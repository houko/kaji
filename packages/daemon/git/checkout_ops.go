//go:build !js

package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// mutationTimeout bounds merges and other history-changing git commands (Paseo uses 120s).
var mutationTimeout = 2 * time.Minute

// Limits for CI check details, as Paseo's github-service (FAILED_CHECK_JOB_LIMIT and the log tail it keeps).
const (
	failedCheckJobLimit = 5
	checkLogTailLines   = 200
	checkLogTailBytes   = 16 * 1024
)

var (
	errDetachedHead       = errors.New("Cannot rename branch in detached HEAD state")
	actionsRunURLRe       = regexp.MustCompile(`/actions/runs/(\d+)(?:/job(?:s)?/(\d+))?`)
	branchSlugValidCharRe = regexp.MustCompile(`^[a-z0-9\-/]+$`)
)

// NewCheckoutError builds a typed checkout error.
func NewCheckoutError(code protocol.CheckoutErrorCode, message string) *protocol.CheckoutError {
	return &protocol.CheckoutError{Code: code, Message: message}
}

// ToCheckoutError maps any error to the typed payload Paseo's toCheckoutError produces.
func ToCheckoutError(err error) *protocol.CheckoutError {
	if err == nil {
		return nil
	}
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) {
		return ce
	}
	return &protocol.CheckoutError{Code: protocol.CheckoutErrUnknown, Message: err.Error()}
}

func (s *Service) requireRepo(ctx context.Context, cwd string) error {
	if !s.IsGitRepo(ctx, cwd) {
		return NewCheckoutError(protocol.CheckoutErrNotGitRepo, "Not a git repository: "+cwd)
	}
	return nil
}

// withMutationTimeout is for a git command that changes the checkout. The end of ctx does not stop it: a client that goes away would leave the change half done.
func withMutationTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), mutationTimeout)
}

// CurrentBranch returns the checked-out branch, or "" when HEAD is detached.
func (s *Service) CurrentBranch(ctx context.Context, cwd string) string {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		if branch, ok := readDirectCurrentBranch(layout); ok {
			return branch
		}
	}
	return currentBranch(ctx, cwd)
}

// currentBranch reads the full ref, because git shortens a branch that shares its name with a tag to heads/<name>.
func currentBranch(ctx context.Context, cwd string) string {
	branch, ok := strings.CutPrefix(strings.TrimSpace(runGitOut(ctx, cwd, "symbolic-ref", "--quiet", "HEAD")), "refs/heads/")
	if !ok {
		return ""
	}
	return branch
}

// branchRef is the full ref of the local branch name, or name itself when there is no such branch, as for a tag, a commit or origin/main. git would take a tag before the branch of the same name.
func (s *Service) branchRef(ctx context.Context, cwd, name string) string {
	if ref := "refs/heads/" + name; s.refExists(ctx, cwd, ref) {
		return ref
	}
	return name
}

// mergeName is how git is told to merge ref: by its short name, which it writes into the commit message, unless that name also means something else.
func mergeName(ctx context.Context, cwd, ref string) string {
	short := strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
	if strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--symbolic-full-name", short)) == ref {
		return short
	}
	return ref
}

func (s *Service) isDirty(ctx context.Context, cwd string) (bool, error) {
	out, err := runGit(ctx, cwd, "--no-optional-locks", "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// trackedChanges reports whether tracked files of cwd differ from HEAD, staged or not.
func trackedChanges(ctx context.Context, cwd string) (bool, error) {
	out, err := runGit(ctx, cwd, "--no-optional-locks", "status", "--porcelain", "--untracked-files=no")
	return strings.TrimSpace(out) != "", err
}

// headCommit is the commit checked out in cwd, or "" before the first one.
func headCommit(ctx context.Context, cwd string) string {
	return strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", "HEAD"))
}

// refuseUnfinished fails while another merge, rebase, cherry-pick or revert waits in cwd: it is the user's to finish, and undoing a failed merge would drop it.
func refuseUnfinished(ctx context.Context, cwd string) error {
	op, err := unfinishedOperation(ctx, cwd)
	if err != nil {
		return err
	}
	if op != "" {
		return NewCheckoutError(protocol.CheckoutErrNotAllowed, fmt.Sprintf("Another %s is not finished in %s: finish or abort it first", op, cwd))
	}
	return nil
}

// readyToMerge fails unless a merge in cwd can be undone without a loss: no operation waits there and no tracked file has uncommitted changes. Untracked files do not matter, a merge never touches them.
func (s *Service) readyToMerge(ctx context.Context, cwd string) error {
	if err := refuseUnfinished(ctx, cwd); err != nil {
		return err
	}
	dirty, err := trackedChanges(ctx, cwd)
	if err != nil {
		return err
	}
	if dirty {
		return NewCheckoutError(protocol.CheckoutErrNotAllowed, cwd+" has uncommitted changes: commit or stash them first")
	}
	return nil
}

func (s *Service) refExists(ctx context.Context, cwd, ref string) bool {
	if layout, ok := s.repoLayout(ctx, cwd); ok {
		if exists, ok := readDirectRefExists(layout, ref); ok {
			return exists
		}
	}
	_, err := runGit(ctx, cwd, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

// worktreePathForBranch returns the worktree that has branch checked out, if any.
func (s *Service) worktreePathForBranch(ctx context.Context, cwd, branch string) string {
	entries, err := s.ListWorktrees(ctx, cwd)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.Branch == branch && !e.Bare {
			return e.Path
		}
	}
	return ""
}

// MergeTargetBranch names the local branch a merge into baseRef changes. It strips refs/heads/ and origin/ from a base ref, refusing other remotes, as Paseo's resolveMergeTargetBranch does.
func MergeTargetBranch(baseRef string) (string, error) {
	ref := strings.TrimSpace(baseRef)
	if strings.HasPrefix(ref, "refs/remotes/") && !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "No local merge target is recorded for base ref "+ref)
	}
	ref = strings.TrimPrefix(ref, "refs/remotes/origin/")
	ref = strings.TrimPrefix(ref, "refs/heads/")
	ref = strings.TrimPrefix(ref, "origin/")
	return ref, nil
}

// MergeToBase merges the current branch of cwd into its base branch, in the worktree that has the base checked out or, failing that, in cwd itself (restoring the original branch afterwards). Strategy "squash" commits a squash merge. The merge is refused while that worktree has an unfinished operation or uncommitted changes to tracked files, and leaves it as it was when it fails.
func (s *Service) MergeToBase(ctx context.Context, req protocol.MergeToBaseRequest) (string, error) {
	cwd := req.Cwd
	if err := s.requireRepo(ctx, cwd); err != nil {
		return "", err
	}
	current := s.CurrentBranch(ctx, cwd)
	if current == "" {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "Unable to determine current branch for merge")
	}
	baseRef := req.BaseRef
	if strings.TrimSpace(baseRef) == "" {
		baseRef = s.DefaultBranch(ctx, cwd)
	}
	base, err := MergeTargetBranch(baseRef)
	if err != nil {
		return "", err
	}
	if base == "" {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "Unable to determine base branch for merge")
	}
	if base == current {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "Cannot merge a branch into itself")
	}
	hasLocal := s.refExists(ctx, cwd, "refs/heads/"+base)
	origin := strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+base))
	if !hasLocal && origin == "" {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "branch not found: "+base)
	}
	if req.RequireCleanTarget {
		if dirty, err := s.isDirty(ctx, cwd); err != nil {
			return "", err
		} else if dirty {
			return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, "Working directory has uncommitted changes.")
		}
	}
	operationCwd := s.worktreePathForBranch(ctx, cwd, base)
	switching := operationCwd == ""
	if switching {
		if operationCwd, err = s.RepoRoot(ctx, cwd); err != nil {
			return "", err
		}
	}
	if err := s.readyToMerge(ctx, operationCwd); err != nil {
		return "", err
	}

	// What follows is done to the end or undone, also when the client goes away.
	ctx = context.WithoutCancel(ctx)
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	// putBack returns the checkout to the branch it was on. The branch that git ends up on counts, not its exit status: when a post-checkout hook fails, git fails after it has switched.
	putBack := func(failed bool) error {
		rctx, cancel := withMutationTimeout(ctx)
		defer cancel()
		if _, err := runGit(rctx, operationCwd, "checkout", current, "--"); err != nil && s.CurrentBranch(rctx, operationCwd) != current {
			return err
		}
		if failed && !hasLocal && s.BranchCommit(rctx, operationCwd, base) == origin {
			// The checkout made the local branch from origin's. One that has moved since holds a commit that must stay.
			_, _ = runGit(rctx, operationCwd, "branch", "-D", "--", base)
		}
		return nil
	}
	if switching {
		args := []string{"checkout", base, "--"}
		if !hasLocal {
			args = []string{"checkout", "-b", base, "--track", "refs/remotes/origin/" + base}
		}
		was := headCommit(ctx, operationCwd)
		if _, err := runGit(mctx, operationCwd, args...); err != nil {
			if s.CurrentBranch(ctx, operationCwd) == current {
				return "", s.undoMerge(ctx, operationCwd, was, base, true, err, "")
			}
			err = fmt.Errorf("nothing was merged, because switching to %s failed: %w", base, err)
			if backErr := putBack(true); backErr != nil {
				return "", fmt.Errorf("%w; %s is no longer on %s: %w", err, operationCwd, current, backErr)
			}
			return "", err
		}
	}
	head := headCommit(ctx, operationCwd)
	mergeErr := func() error {
		if req.Strategy != protocol.MergeMethodSquash {
			_, err := runGit(mctx, operationCwd, "merge", "--no-edit", mergeName(mctx, operationCwd, "refs/heads/"+current))
			return err
		}
		if _, err := runGit(mctx, operationCwd, "merge", "--squash", "refs/heads/"+current); err != nil {
			return err
		}
		if !s.HasStagedChanges(mctx, operationCwd) {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, fmt.Sprintf("%s already has every change of %s", base, current))
		}
		msg := strings.TrimSpace(req.CommitMessage)
		if msg == "" {
			msg = fmt.Sprintf("Squash merge %s into %s", current, base)
		}
		_, err := runGit(mctx, operationCwd, "commit", "-m", msg)
		return err
	}()
	if mergeErr != nil {
		mergeErr = s.undoMerge(ctx, operationCwd, head, "refs/heads/"+current, true, mergeErr, fmt.Sprintf("Merge conflict while merging %s into %s", current, base))
	}
	if switching {
		if err := putBack(mergeErr != nil); err != nil {
			if mergeErr == nil {
				return "", fmt.Errorf("merged %s into %s, but %s is still on %s: %w", current, base, operationCwd, base, err)
			}
			return "", fmt.Errorf("%w; %s is still on %s: %w", mergeErr, operationCwd, base, err)
		}
	}
	if mergeErr != nil {
		return "", mergeErr
	}
	return operationCwd, nil
}

// MergeFromBase merges the base branch into the current branch of cwd, choosing between the local base and origin's copy whichever has more commits of its own.
func (s *Service) MergeFromBase(ctx context.Context, req protocol.MergeFromBaseRequest) error {
	cwd := req.Cwd
	if err := s.requireRepo(ctx, cwd); err != nil {
		return err
	}
	current := s.CurrentBranch(ctx, cwd)
	if current == "" {
		return NewCheckoutError(protocol.CheckoutErrNotAllowed, "Unable to determine current branch for merge")
	}
	baseRef := strings.TrimSpace(req.BaseRef)
	if baseRef == "" {
		baseRef = s.DefaultBranch(ctx, cwd)
	}
	if baseRef == "" {
		return NewCheckoutError(protocol.CheckoutErrNotAllowed, "Unable to determine base branch for merge")
	}
	requireClean := req.RequireCleanTarget == nil || *req.RequireCleanTarget
	if requireClean {
		if dirty, err := s.isDirty(ctx, cwd); err != nil {
			return err
		} else if dirty {
			return NewCheckoutError(protocol.CheckoutErrNotAllowed, "Working directory has uncommitted changes.")
		}
	}
	if err := refuseUnfinished(ctx, cwd); err != nil {
		return err
	}
	dirty, err := trackedChanges(ctx, cwd)
	if err != nil {
		return err
	}
	best, err := s.mostAheadBaseRef(ctx, cwd, baseRef)
	if err != nil {
		return err
	}
	if best == "refs/heads/"+current {
		return nil
	}
	best = mergeName(ctx, cwd, best)
	mctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	head := headCommit(mctx, cwd)
	if _, err := runGit(mctx, cwd, "merge", "--no-edit", best); err != nil {
		return s.undoMerge(ctx, cwd, head, best, !dirty, err, fmt.Sprintf("Merge conflict while merging %s into %s. Please merge manually.", best, current))
	}
	return nil
}

// mostAheadBaseRef ports Paseo's resolveMostAheadBaseRef, returning the full ref of a branch: prefer origin/<base> when it has more commits of its own than the local branch.
func (s *Service) mostAheadBaseRef(ctx context.Context, cwd, baseRef string) (string, error) {
	if strings.HasPrefix(baseRef, "refs/") {
		if s.refExists(ctx, cwd, baseRef) {
			return baseRef, nil
		}
		return "", NewCheckoutError(protocol.CheckoutErrUnknown, "Base ref not found: "+baseRef)
	}
	name := strings.TrimPrefix(baseRef, "origin/")
	local, origin := "refs/heads/"+name, "refs/remotes/origin/"+name
	hasLocal, hasOrigin := s.refExists(ctx, cwd, local), s.refExists(ctx, cwd, origin)
	switch {
	case hasLocal && !hasOrigin:
		return local, nil
	case !hasLocal && hasOrigin:
		return origin, nil
	case !hasLocal && !hasOrigin:
		if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", baseRef+"^{commit}"); err != nil {
			return "", NewCheckoutError(protocol.CheckoutErrUnknown, "Base ref not found: "+baseRef)
		}
		return baseRef, nil
	}
	out, err := runGit(ctx, cwd, "rev-list", "--left-right", "--count", local+"..."+origin)
	if err != nil {
		return local, nil
	}
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return local, nil
	}
	localOnly, err1 := strconv.Atoi(fields[0])
	originOnly, err2 := strconv.Atoi(fields[1])
	if err1 == nil && err2 == nil && originOnly > localOnly {
		return origin, nil
	}
	return local, nil
}

// undoMerge puts cwd back to how it was before the merge of other that failed with mergeErr, and returns the error to report: MERGE_CONFLICT with message when files conflicted, else mergeErr. The caller has checked that no other operation was in progress. head is the commit cwd was on, and clean says that its tracked files had no changes; otherwise only a merge that git did start is undone. What was done to the files meanwhile is not lost, see resetMerge.
func (s *Service) undoMerge(ctx context.Context, cwd, head, other string, clean bool, mergeErr error, message string) error {
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	files := unmergedFiles(ctx, cwd)
	_, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	merging := err == nil
	var ge *gitCmdError
	ofGit := errors.As(mergeErr, &ge)
	left, note := "", ""
	if now := headCommit(ctx, cwd); now != head {
		if ofGit && errors.Is(ge.err, context.DeadlineExceeded) && s.mergeMade(ctx, cwd, head, other, ge.args[0]) {
			return fmt.Errorf("the merge is done, as commit %s in %s, but a hook that git runs after it did not finish: %w", shortID(now), cwd, mergeErr)
		}
		left = fmt.Sprintf("; the commit %s, which was made in %s meanwhile, stays", shortID(now), cwd)
	}
	// Without a MERGE_HEAD the merge was a squash, whose commit failed, or was stopped. Any other command that fails without a conflict has changed nothing.
	stopped := ofGit && !merging && left == "" && ge.args[0] != "commit" && errors.Is(ge.err, context.DeadlineExceeded)
	if merging || stopped || clean && (len(files) > 0 || !ofGit || ge.args[0] == "commit") {
		kept, err := s.resetMerge(ctx, cwd, other, files, clean, merging, stopped)
		if err != nil {
			left += fmt.Sprintf("; the unfinished merge is still in %s: %v", cwd, err)
		}
		note = kept
	}
	if len(files) > 0 {
		return &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: message + left + note, ConflictFiles: files, Operation: protocol.GitOperationMerge}
	}
	if said, refused := s.mergeHookOutput(ctx, cwd, mergeErr); refused {
		text := "a commit hook refused the merge"
		if left == "" {
			text += ", which was undone"
		}
		if said != "" {
			text += ": " + said
		}
		return errors.New(text + left + note)
	}
	if left+note != "" {
		return errors.New(mergeErr.Error() + left + note)
	}
	return mergeErr
}

// mergeMade reports whether git had already committed the merge of other onto head in cwd when it was stopped in command, which is merge, or commit for a squash. Its last hooks run after that.
func (s *Service) mergeMade(ctx context.Context, cwd, head, other, command string) bool {
	switch command {
	case "merge":
		return s.IsAncestor(ctx, cwd, other, "HEAD")
	case "commit":
		return strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "HEAD^@")) == head && !s.HasStagedChanges(ctx, cwd)
	}
	return false
}

// changedNames lists the files git diff reports with args, relative to the repository root. A renamed file is listed under both names.
func changedNames(ctx context.Context, cwd string, args ...string) ([]string, error) {
	out, err := runGit(ctx, cwd, append([]string{"diff", "--name-only", "--no-renames", "-z"}, args...)...)
	return slices.Compact(nulList(out)), err
}

// resetMerge puts the files that the unfinished merge of other changed in cwd back to the commit cwd is on. The merge may have run for minutes, so an edit made meanwhile, by a person or by a hook, survives: it stays where it is in a file the merge did not touch, and goes into a commit under refs/kaji/merge-undo otherwise, which the returned text names. unmerged are the files with conflicts, which git leaves as soon as it finds them. clean says that no tracked file had changes before, merging that there is a MERGE_HEAD, and stopped that git ran out of time.
func (s *Service) resetMerge(ctx context.Context, cwd, other string, unmerged []string, clean, merging, stopped bool) (string, error) {
	edited, err := changedNames(ctx, cwd)
	if err != nil {
		return "", err
	}
	staged, err := changedNames(ctx, cwd, "--cached", "HEAD")
	if err != nil {
		return "", err
	}
	note := ""
	// add is what has to enter the index to be kept, keep every file to name, and leave what was staged beside the merge.
	var add, keep, leave []string
	if len(staged) == 0 && stopped {
		// git writes the files before the index, so those it got to look like edits.
		note = "; git was stopped while it wrote files, some of which may be left in " + cwd
		if clean {
			add, keep = []string{"."}, edited
		}
	}
	if len(staged) > 0 {
		// The index differs from the merge itself where something was staged since. A git before 2.38 cannot tell, and everything counts as that.
		byMerge, since := staged, staged
		result, _ := runGit(ctx, cwd, "merge-tree", "--write-tree", "HEAD", other)
		if tree, _, _ := strings.Cut(result, "\n"); tree != "" {
			if byMerge, err = changedNames(ctx, cwd, "HEAD", tree); err != nil {
				return "", err
			}
			if since, err = changedNames(ctx, cwd, "--cached", tree); err != nil {
				return "", err
			}
		}
		for _, name := range staged {
			later := slices.Contains(edited, name)
			switch {
			case slices.Contains(unmerged, name):
				add = append(add, name)
			case slices.Contains(since, name) && !slices.Contains(byMerge, name):
				leave = append(leave, name)
			case slices.Contains(since, name) || later:
				keep = append(keep, name)
				if later {
					add = append(add, name)
				}
			}
		}
	}
	atRoot := func(names []string) []string {
		specs := make([]string, len(names))
		for i, name := range names {
			specs[i] = ":(top,literal)" + name
			if name == "." {
				// Taken literally, a dot names no file.
				specs[i] = ":(top)"
			}
		}
		return specs
	}
	if len(leave) > 0 {
		if _, err := runGit(ctx, cwd, append([]string{"reset", "--quiet", "--"}, atRoot(leave)...)...); err != nil {
			return "", err
		}
	}
	if len(keep) > 0 {
		// Through the index, because reset then refuses a file that changes once more.
		if len(add) > 0 {
			if _, err := runGit(ctx, cwd, append([]string{"add", "-u", "--"}, atRoot(add)...)...); err != nil {
				return "", err
			}
		}
		tree, err := runGit(ctx, cwd, "write-tree")
		if err != nil {
			return "", err
		}
		ref := fmt.Sprintf("refs/kaji/merge-undo/%d", time.Now().UnixNano())
		if _, err := PinTree(ctx, cwd, ref, strings.TrimSpace(tree)); err != nil {
			return "", err
		}
		names := strings.Join(keep[:min(len(keep), 5)], ", ")
		if more := len(keep) - 5; more > 0 {
			names += fmt.Sprintf(" and %d more", more)
		}
		note += fmt.Sprintf("; what %s held by then is kept in %s", names, ref)
	}
	args := []string{"reset", "--merge"}
	if merging {
		// This also brings back what git set aside for merge.autoStash.
		args = []string{"merge", "--abort"}
	}
	_, err = runGit(ctx, cwd, args...)
	return note, err
}

// mergeHookOutput reports whether a commit hook stopped the merge that failed with err, and what was printed. git itself names no hook, and asks to finish the merge, which is undone by then.
func (s *Service) mergeHookOutput(ctx context.Context, cwd string, err error) (string, bool) {
	const unfinished = "Not committing merge; use 'git commit' to complete the merge."
	var ge *gitCmdError
	if !errors.As(err, &ge) || errors.Is(ge.err, context.DeadlineExceeded) {
		return "", false
	}
	if strings.Contains(ge.stderr, unfinished) {
		return strings.TrimSpace(strings.Replace(ge.stderr, unfinished, "", 1)), true
	}
	// A squash merge is committed by git commit.
	return ge.output(), ge.args[0] == "commit" && classifyCommitOutput(ge.output(), s.hasCommitHook(ctx, cwd)) != nil
}

// ValidateBranchSlug ports Paseo's validateBranchSlug (protocol/src/branch-slug.ts).
func ValidateBranchSlug(slug string) error {
	switch {
	case slug == "":
		return errors.New("Branch name cannot be empty")
	case len(slug) > 100:
		return errors.New("Branch name too long (max 100 characters)")
	case !branchSlugValidCharRe.MatchString(slug):
		return errors.New("Branch name must contain only lowercase letters, numbers, hyphens, and forward slashes")
	case strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-"):
		return errors.New("Branch name cannot start or end with a hyphen")
	case strings.Contains(slug, "--"):
		return errors.New("Branch name cannot have consecutive hyphens")
	case strings.HasPrefix(slug, "/") || strings.HasSuffix(slug, "/") || strings.Contains(slug, "//"):
		return errors.New("Branch name cannot have empty path segments")
	}
	return nil
}

// RenameBranch renames the checked-out branch of cwd and returns its new name.
func (s *Service) RenameBranch(ctx context.Context, cwd, newName string) (string, error) {
	if err := ValidateBranchSlug(newName); err != nil {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, err.Error())
	}
	if err := s.requireRepo(ctx, cwd); err != nil {
		return "", err
	}
	if s.CurrentBranch(ctx, cwd) == "" {
		return "", NewCheckoutError(protocol.CheckoutErrNotAllowed, errDetachedHead.Error())
	}
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	if _, err := runGit(ctx, cwd, "branch", "-m", newName); err != nil {
		return "", err
	}
	return s.CurrentBranch(ctx, cwd), nil
}

// BranchCommit is the commit local branch name points at, or "" when there is no such branch.
func (s *Service) BranchCommit(ctx context.Context, cwd, name string) string {
	return strings.TrimSpace(runGitOut(ctx, cwd, "rev-parse", "--verify", "--quiet", "refs/heads/"+name))
}

// ownWorkRe matches what git logs for a commit made in a checkout. A fast-forward, a reset and a switch take over commits that exist already.
var ownWorkRe = regexp.MustCompile(`^(?:commit|cherry-pick|revert|am)\b|\((?:pick|reword|squash|fixup|continue)\): |: Merge made by `)

// HasOwnWork reports whether HEAD of the checkout cwd contains a commit that was made there, going by the log git keeps of where HEAD was.
func (s *Service) HasOwnWork(ctx context.Context, cwd string) bool {
	for line := range strings.Lines(runGitOut(ctx, cwd, "reflog", "show", "--format=%H %gs", "HEAD", "--")) {
		commit, action, _ := strings.Cut(strings.TrimSpace(line), " ")
		if ownWorkRe.MatchString(action) && s.IsAncestor(ctx, cwd, commit, "HEAD") {
			return true
		}
	}
	return false
}

// ValidateBranch reports whether a branch exists locally or only on origin, after checking it is a well-formed ref name.
func (s *Service) ValidateBranch(ctx context.Context, cwd, name string) protocol.ValidateBranchResponse {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, "-") {
		return protocol.ValidateBranchResponse{Error: "Invalid branch name"}
	}
	if err := s.requireRepo(ctx, cwd); err != nil {
		return protocol.ValidateBranchResponse{Error: err.Error()}
	}
	if _, err := runGit(ctx, cwd, "check-ref-format", "--branch", name); err != nil {
		return protocol.ValidateBranchResponse{Error: "Invalid branch name: " + name}
	}
	short := strings.TrimPrefix(name, "refs/heads/")
	if commit := s.BranchCommit(ctx, cwd, short); commit != "" {
		return protocol.ValidateBranchResponse{Exists: true, ResolvedRef: short, Commit: commit}
	}
	remote := strings.TrimPrefix(short, "origin/")
	if s.refExists(ctx, cwd, "refs/remotes/origin/"+remote) {
		return protocol.ValidateBranchResponse{Exists: true, ResolvedRef: "origin/" + remote, IsRemote: true}
	}
	return protocol.ValidateBranchResponse{}
}

// CommitDiff returns the changes one commit introduced relative to its first parent (the root commit against the empty tree), optionally narrowed to one path, with a combined patch for rendering.
func (s *Service) CommitDiff(ctx context.Context, cwd, sha, path, oldPath string) (protocol.CommitDiffResponse, error) {
	resp := protocol.CommitDiffResponse{Cwd: cwd, Sha: sha}
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return resp, NewCheckoutError(protocol.CheckoutErrNotGitRepo, "Not a git repository: "+cwd)
	}
	sha = strings.TrimSpace(sha)
	if sha == "" || strings.HasPrefix(sha, "-") {
		return resp, NewCheckoutError(protocol.CheckoutErrUnknown, "Commit sha is required")
	}
	normPath, normOldPath := rootName(path), rootName(oldPath)

	// Fast path: resolve full hex OID, HEAD, or local branch directly without spawning git
	// and return the cached immutable commit diff when .gitattributes are unchanged.
	if directOID, ok := readDirectCommitOID(layout, sha); ok {
		key := commitDiffKey{
			commonDir: layout.commonDir,
			sha:       directOID,
			path:      normPath,
			oldPath:   normOldPath,
		}
		if cached, hit := s.commitDiffs.get(key, layout.topLevel, cwd); hit {
			return cached, nil
		}
	}

	if ctx.Err() != nil {
		return s.commitDiffUncached(ctx, cwd, layout, sha, normPath, normOldPath)
	}
	flightKey := layout.commonDir + "\x00" + layout.topLevel + "\x00" + sha + "\x00" + normPath + "\x00" + normOldPath
	runCtx := context.WithoutCancel(ctx)
	ch := s.commitDiffFlight.DoChan(flightKey, func() (any, error) {
		return s.commitDiffUncached(runCtx, layout.topLevel, layout, sha, normPath, normOldPath)
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			out := res.Val.(protocol.CommitDiffResponse)
			out.Cwd = cwd
			return out, res.Err
		}
		return cloneCommitDiffResponse(res.Val.(protocol.CommitDiffResponse), cwd), nil
	case <-ctx.Done():
		return resp, ctx.Err()
	}
}

func (s *Service) commitDiffUncached(ctx context.Context, cwd string, layout repoLayout, sha, path, oldPath string) (protocol.CommitDiffResponse, error) {
	resp := protocol.CommitDiffResponse{Cwd: cwd, Sha: sha}
	attrStamp := readGitAttrStamp(layout.topLevel, layout.commonDir)
	out, err := runGit(ctx, cwd, "--no-optional-locks", "log", "-1", "--format=%H%x00%P%x00%s", sha+"^{commit}")
	if err != nil {
		return resp, NewCheckoutError(protocol.CheckoutErrUnknown, "Unknown commit: "+sha)
	}
	parts := strings.SplitN(strings.TrimSuffix(out, "\n"), "\x00", 3)
	if len(parts) < 3 {
		return resp, NewCheckoutError(protocol.CheckoutErrUnknown, "Unknown commit: "+sha)
	}
	full := strings.ToLower(strings.TrimSpace(parts[0]))
	cacheKey := commitDiffKey{
		commonDir: layout.commonDir,
		sha:       full,
		path:      path,
		oldPath:   oldPath,
	}
	// Short SHAs, HEAD~N, or tags may resolve to a commit OID already in the cache.
	if cached, hit := s.commitDiffs.get(cacheKey, layout.topLevel, cwd); hit {
		return cached, nil
	}

	resp.Sha = full
	resp.Subject = strings.TrimSpace(parts[2])
	parent := emptyTreeObjectID
	if pFields := strings.Fields(parts[1]); len(pFields) > 0 {
		parent = pFields[0]
	}
	spec := diffSpec{args: []string{"diff", parent, full}, oldRef: parent, newRef: full}
	// A single file asked for by path loads in full, even a large generated one.
	if path != "" {
		spec.paths = []string{path}
		if oldPath != "" {
			// git finds a rename only with both of its paths.
			spec.paths = append(spec.paths, oldPath)
		}
		spec.loadGenerated = true
	}
	budget := newDiffBudget(spec.paths, spec.loadGenerated)
	files, err := s.trackedDiff(ctx, cwd, spec, false, budget)
	if err != nil {
		return resp, err
	}
	if path != "" {
		narrowed := files[:0]
		for _, f := range files {
			if f.Path == path {
				narrowed = append(narrowed, f)
			}
		}
		if len(narrowed) == 0 {
			return resp, NewCheckoutError(protocol.CheckoutErrUnknown, fmt.Sprintf("commit %s does not change %s", shortID(full), path))
		}
		files = narrowed
	}
	var patch strings.Builder
	for _, f := range files {
		switch {
		case f.Binary:
			fmt.Fprintf(&patch, "# %s: binary diff omitted\n", f.Path)
		case f.TooLarge && f.Patch == "":
			fmt.Fprintf(&patch, "# %s: diff too large omitted\n", f.Path)
		case f.Deferred && f.Generated:
			fmt.Fprintf(&patch, "# %s: generated file diff omitted\n", f.Path)
		case f.Deferred:
			fmt.Fprintf(&patch, "# %s: diff omitted, too many changes\n", f.Path)
		default:
			patch.WriteString(f.Patch)
		}
	}
	resp.Files = files
	resp.Patch = patch.String()
	resp.Truncated = budget.exhausted
	if ctx.Err() == nil {
		s.commitDiffs.set(cacheKey, attrStamp, resp)
	}
	return resp, nil
}

// runGH runs the gh CLI in cwd with prompts disabled.
func runGH(ctx context.Context, cwd string, args ...string) ([]byte, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("gh %s: %s", args[0], msg)
	}
	return stdout.Bytes(), nil
}

func normalizeMergeMethod(method string) (string, error) {
	switch m := strings.ToLower(strings.TrimSpace(method)); m {
	case "":
		return protocol.MergeMethodSquash, nil
	case protocol.MergeMethodSquash, protocol.MergeMethodMerge, protocol.MergeMethodRebase:
		return m, nil
	default:
		return "", fmt.Errorf("unsupported merge method %q", method)
	}
}

// MergePRWithMethod merges a pull request via gh with the given method (squash, merge or rebase).
func (s *Service) MergePRWithMethod(ctx context.Context, cwd string, number int, method string) error {
	return s.mergeGitHubPR(ctx, cwd, number, method, "")
}

// mergeGitHubPR merges via gh; a non-empty headSHA passes --match-head-commit, so GitHub refuses the merge when the head moved.
func (s *Service) mergeGitHubPR(ctx context.Context, cwd string, number int, method, headSHA string) error {
	m, err := normalizeMergeMethod(method)
	if err != nil {
		return err
	}
	args := []string{"pr", "merge"}
	if number > 0 {
		args = append(args, strconv.Itoa(number))
	}
	args = append(args, "--"+m)
	if headSHA != "" {
		args = append(args, "--match-head-commit", headSHA)
	}
	_, err = runGH(ctx, cwd, args...)
	return err
}

// SetPRAutoMerge enables auto-merge with a method, or disables it, on a pull request (the current branch's when number is 0).
func (s *Service) SetPRAutoMerge(ctx context.Context, cwd string, number int, enabled bool, method string) error {
	args := []string{"pr", "merge"}
	if number > 0 {
		args = append(args, strconv.Itoa(number))
	}
	if enabled {
		if strings.TrimSpace(method) == "" {
			return errors.New("mergeMethod is required when enabling auto-merge")
		}
		m, err := normalizeMergeMethod(method)
		if err != nil {
			return err
		}
		args = append(args, "--auto", "--"+m)
	} else {
		if strings.TrimSpace(method) != "" {
			return errors.New("mergeMethod is not allowed when disabling auto-merge")
		}
		args = append(args, "--disable-auto")
	}
	_, err := runGH(ctx, cwd, args...)
	return err
}

// ParseActionsCheckURL extracts the workflow run id and job id from a GitHub Actions details URL.
func ParseActionsCheckURL(u string) (runID, jobID int64) {
	m := actionsRunURLRe.FindStringSubmatch(u)
	if m == nil {
		return 0, 0
	}
	runID, _ = strconv.ParseInt(m[1], 10, 64)
	if m[2] != "" {
		jobID, _ = strconv.ParseInt(m[2], 10, 64)
	}
	return runID, jobID
}

func isFailedConclusion(c string) bool {
	switch strings.ToLower(c) {
	case "failure", "timed_out", "cancelled", "startup_failure", "action_required":
		return true
	}
	return false
}

// tailLog keeps the last checkLogTailLines lines and checkLogTailBytes bytes of a log.
func tailLog(log string) (string, bool) {
	return tailLogLines(log, checkLogTailLines)
}

// tailLogLines keeps the last n lines of a log (checkLogTailLines when unset, at most protocol.MaxCILogTailLines), within a byte budget that grows with n from checkLogTailBytes at checkLogTailLines.
func tailLogLines(log string, n int) (string, bool) {
	if n <= 0 {
		n = checkLogTailLines
	}
	n = min(n, protocol.MaxCILogTailLines)
	maxBytes := max(checkLogTailBytes, checkLogTailBytes*n/checkLogTailLines)
	log = strings.TrimRight(log, "\n")
	truncated := false
	lines := strings.Split(log, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
		truncated = true
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxBytes {
		out = out[len(out)-maxBytes:]
		if i := strings.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
		truncated = true
	}
	return out, truncated
}

// CheckDetails loads a CI check's failed GitHub Actions jobs and the tails of their logs (req.TailLines lines, checkLogTailLines when unset). Checks outside GitHub Actions return their name and URL only.
func (s *Service) CheckDetails(ctx context.Context, req protocol.CheckDetailsRequest) (protocol.CheckDetails, error) {
	details := protocol.CheckDetails{Name: req.Name, URL: req.URL}
	runID, jobID := req.WorkflowRunID, req.JobID
	if runID == 0 {
		runID, jobID = ParseActionsCheckURL(req.URL)
	}
	if runID == 0 {
		if req.URL == "" {
			return details, errors.New("Check details request must address a check by URL or workflowRunId")
		}
		return details, nil
	}
	details.WorkflowRunID = runID
	tctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	out, err := runGH(tctx, req.Cwd, "run", "view", strconv.FormatInt(runID, 10), "--json", "name,status,conclusion,url,jobs")
	if err != nil {
		return details, err
	}
	var run struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		URL        string `json:"url"`
		Jobs       []struct {
			DatabaseID int64  `json:"databaseId"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			URL        string `json:"url"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(out, &run); err != nil {
		return details, err
	}
	if details.Name == "" {
		details.Name = run.Name
	}
	details.Status = strings.ToLower(run.Status)
	details.Conclusion = strings.ToLower(run.Conclusion)
	if details.URL == "" {
		details.URL = run.URL
	}
	var failed []protocol.CheckFailedJob
	for _, j := range run.Jobs {
		if jobID != 0 && j.DatabaseID != jobID {
			continue
		}
		if !isFailedConclusion(j.Conclusion) {
			continue
		}
		failed = append(failed, protocol.CheckFailedJob{JobID: j.DatabaseID, Name: j.Name, Status: strings.ToLower(j.Status), Conclusion: strings.ToLower(j.Conclusion), URL: j.URL})
	}
	if len(failed) > failedCheckJobLimit {
		failed = failed[:failedCheckJobLimit]
		details.Truncated = true
	}
	for i := range failed {
		logOut, err := runGH(tctx, req.Cwd, "run", "view", "--job", strconv.FormatInt(failed[i].JobID, 10), "--log-failed")
		if err != nil {
			continue
		}
		failed[i].LogTail, failed[i].LogTruncated = tailLogLines(string(logOut), req.TailLines)
		details.Truncated = details.Truncated || failed[i].LogTruncated
	}
	details.FailedJobs = failed
	return details, nil
}

// PRTimeline returns a pull request's reviews and comments, oldest first.
func (s *Service) PRTimeline(ctx context.Context, cwd string, number int) ([]protocol.PullRequestTimelineItem, error) {
	if number <= 0 {
		return nil, errors.New("Pull request timeline request has invalid PR identity")
	}
	out, err := runGH(ctx, cwd, "pr", "view", strconv.Itoa(number), "--json", "reviews,comments")
	if err != nil {
		return nil, err
	}
	return parsePRTimeline(out)
}

func parsePRTimeline(out []byte) ([]protocol.PullRequestTimelineItem, error) {
	type author struct {
		Login string `json:"login"`
	}
	var raw struct {
		Reviews []struct {
			Author      author    `json:"author"`
			State       string    `json:"state"`
			Body        string    `json:"body"`
			SubmittedAt time.Time `json:"submittedAt"`
		} `json:"reviews"`
		Comments []struct {
			Author    author    `json:"author"`
			Body      string    `json:"body"`
			URL       string    `json:"url"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	items := make([]protocol.PullRequestTimelineItem, 0, len(raw.Reviews)+len(raw.Comments))
	for _, r := range raw.Reviews {
		items = append(items, protocol.PullRequestTimelineItem{Kind: "review", Author: r.Author.Login, State: strings.ToLower(r.State), Body: r.Body, CreatedAt: r.SubmittedAt})
	}
	for _, c := range raw.Comments {
		items = append(items, protocol.PullRequestTimelineItem{Kind: "comment", Author: c.Author.Login, Body: c.Body, URL: c.URL, CreatedAt: c.CreatedAt})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}
