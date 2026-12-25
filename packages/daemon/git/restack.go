//go:build !js

package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxRestackFiles caps the files a mismatched restack lists.
const maxRestackFiles = 100

// ErrRestackDirty refuses a restack while the worktree has uncommitted changes to tracked files: the session's rewrite could sweep them into a commit, and a reset to the old head would discard them.
var ErrRestackDirty = errors.New("the worktree has uncommitted changes; commit or stash them before restacking")

// ErrRestackResetDirty refuses to reset a restack while tracked files have uncommitted changes, which a hard reset would discard.
var ErrRestackResetDirty = errors.New("the worktree has uncommitted changes that a reset would discard; commit or stash them first")

// ErrRestackNoCommits refuses a restack of a branch with no commits beyond its base branch.
var ErrRestackNoCommits = errors.New("the branch has no commits beyond its base branch to restack")

// PrepareRestack records the branch's head, its tree hash, the commit where it left base and its commit count, and saves the head under a new refs/kaji/restack/<unix-ts> ref so a rewrite can be undone. It refuses a detached head, the base branch itself, a worktree with uncommitted changes to tracked files and a branch with no commits beyond base. Untracked files do not block it: they are not in any commit and a reset leaves them alone.
func (s *Service) PrepareRestack(ctx context.Context, cwd, base string, now time.Time) (protocol.Restack, error) {
	st := s.LocalStatus(ctx, cwd, base)
	if !st.IsGitRepo {
		return protocol.Restack{}, errors.New("the workspace is not a git repository")
	}
	switch {
	case st.Branch == "" || st.Branch == "(detached)":
		return protocol.Restack{}, errors.New("the worktree has no branch checked out")
	case st.Branch == st.BaseBranch:
		return protocol.Restack{}, fmt.Errorf("the worktree is on its base branch %s", st.BaseBranch)
	case st.StagedCount > 0 || st.ModifiedCount > 0 || len(st.ConflictFiles) > 0:
		return protocol.Restack{}, ErrRestackDirty
	}
	r := protocol.Restack{Cwd: cwd, Branch: st.Branch, Base: st.BaseBranch}
	var err error
	if r.OldHead, err = revParse(ctx, cwd, "HEAD"); err != nil {
		return protocol.Restack{}, err
	}
	if r.OldTree, err = revParse(ctx, cwd, "HEAD^{tree}"); err != nil {
		return protocol.Restack{}, err
	}
	if r.MergeBase, err = s.branchPoint(ctx, cwd, r.Base); err != nil {
		return protocol.Restack{}, fmt.Errorf("no common history with %s: %w", r.Base, err)
	}
	if r.OldCommits, err = countCommits(ctx, cwd, r.MergeBase, "HEAD"); err != nil {
		return protocol.Restack{}, err
	}
	if r.OldCommits == 0 {
		return protocol.Restack{}, ErrRestackNoCommits
	}
	// The branch was pushed when its upstream already holds commits of the branch, which the rewrite replaces.
	if st.Upstream != "" {
		if n, err := countCommits(ctx, cwd, r.MergeBase, "@{upstream}"); err == nil && n > 0 {
			r.Pushed = true
		}
	}
	// Refs are shared by every worktree of the repository, so a ref taken in the same second gets the next free timestamp; update-ref with an empty old value refuses to overwrite one.
	for ts := now.Unix(); ; ts++ {
		ref := protocol.RestackBackupRef(ts)
		if _, err := runGit(ctx, cwd, "update-ref", ref, r.OldHead, ""); err == nil {
			r.BackupRef = ref
			break
		}
		if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", ref); err != nil {
			return protocol.Restack{}, fmt.Errorf("save the old head as %s: %w", ref, err)
		}
	}
	return r, nil
}

// VerifyRestack fills r's new head and commit count and compares the head's tree with the recorded one: an equal tree settles it as RestackEqual, a different one as RestackMismatch with the files that differ from the old head.
func (s *Service) VerifyRestack(ctx context.Context, r protocol.Restack) (protocol.Restack, error) {
	head, err := revParse(ctx, r.Cwd, "HEAD")
	if err != nil {
		return r, err
	}
	tree, err := revParse(ctx, r.Cwd, "HEAD^{tree}")
	if err != nil {
		return r, err
	}
	r.NewHead = head
	since := r.MergeBase
	// A session that replayed the branch onto a newer base moved the merge base; the new commits are counted from where the branch now leaves its base.
	if point, err := s.branchPoint(ctx, r.Cwd, r.Base); err == nil {
		since = point
	}
	if r.NewCommits, err = countCommits(ctx, r.Cwd, since, "HEAD"); err != nil {
		return r, err
	}
	r.Files = nil
	if tree == r.OldTree {
		r.Status = protocol.RestackEqual
		return r, nil
	}
	r.Status = protocol.RestackMismatch
	stats, err := diffStats(ctx, r.Cwd, r.OldHead, "HEAD")
	if err != nil {
		return r, err
	}
	for i, f := range stats {
		if i == maxRestackFiles {
			break
		}
		r.Files = append(r.Files, protocol.RestackFileStat{Path: f.Path, Additions: f.Additions, Deletions: f.Deletions})
	}
	return r, nil
}

// ResetRestack hard-resets the restacked branch to the old head saved in r.BackupRef. It refuses when the worktree has moved to another branch, when the branch gained commits after the restack, when tracked files have uncommitted changes, and when an untracked file stands where the old head has one, so the reset only ever discards the rewrite it was asked to undo.
func (s *Service) ResetRestack(ctx context.Context, r protocol.Restack) error {
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	if branch := cmp.Or(s.CurrentBranch(ctx, r.Cwd), "HEAD"); branch != r.Branch {
		return fmt.Errorf("the worktree is on %s now, not the restacked branch %s", branch, r.Branch)
	}
	head, err := revParse(ctx, r.Cwd, "HEAD")
	if err != nil {
		return err
	}
	if r.NewHead != "" && head != r.NewHead {
		return fmt.Errorf("%s has new commits since the restack; reset it by hand to %s if you still want the old head", r.Branch, r.BackupRef)
	}
	if st := s.LocalStatus(ctx, r.Cwd, r.Base); st.StagedCount > 0 || st.ModifiedCount > 0 || len(st.ConflictFiles) > 0 {
		return ErrRestackResetDirty
	}
	root, err := s.RepoRoot(ctx, r.Cwd)
	if err != nil {
		return err
	}
	back, err := runGit(ctx, root, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", "HEAD", r.BackupRef)
	if err != nil {
		return err
	}
	var taken []string
	for _, name := range nulList(back) {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			// Any case, as a file system that ignores it finds the file under another name.
			taken = append(taken, ":(top,literal,icase)"+name)
		}
	}
	if len(taken) > 0 {
		// What stands there can be tracked: a folder that replaced the file, or the file with its name in another case. Ignored files are listed too.
		untracked, err := runGit(ctx, root, append([]string{"ls-files", "--others", "-z", "--"}, taken...)...)
		if err != nil {
			return err
		}
		if inWay := nulList(untracked); len(inWay) > 0 {
			return fmt.Errorf("the reset would overwrite files that git does not track: %s; move them away first", strings.Join(inWay, ", "))
		}
	}
	// Unlike --hard, --keep fails instead of overwriting.
	_, err = runGit(ctx, root, "reset", "--keep", r.BackupRef)
	return err
}

// DeleteRestackRef drops the backup ref of a restack that never reached its session or rewrote nothing.
func (s *Service) DeleteRestackRef(ctx context.Context, r protocol.Restack) {
	if r.BackupRef != "" {
		// The restack may have failed because its client went away.
		ctx, cancel := withMutationTimeout(ctx)
		defer cancel()
		_, _ = runGit(ctx, r.Cwd, "update-ref", "-d", r.BackupRef, r.OldHead)
	}
}

func revParse(ctx context.Context, cwd, rev string) (string, error) {
	out, err := runGit(ctx, cwd, "rev-parse", "--verify", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func countCommits(ctx context.Context, cwd, from, to string) (int, error) {
	out, err := runGit(ctx, cwd, "rev-list", "--count", from+".."+to)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}
