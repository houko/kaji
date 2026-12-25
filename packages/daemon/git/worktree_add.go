//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// worktreeAddTimeout bounds one git worktree add or switch. Checking out a large repository, downloading its LFS files and running its post-checkout hook take minutes.
var worktreeAddTimeout = 30 * time.Minute

// WorktreeAddError is a worktree that could not be created.
type WorktreeAddError struct {
	Message string
	// Left is set when something this call created could not be removed again.
	Left bool
	Err  error
}

func (e *WorktreeAddError) Error() string { return e.Message }
func (e *WorktreeAddError) Unwrap() error { return e.Err }

var (
	worktreeBranchTakenRe = regexp.MustCompile(`a branch named '.*' already exists`)
	worktreeDirTakenRe    = regexp.MustCompile(`(?m)^fatal: '.*' already exists$`)
	worktreeRegisteredRe  = regexp.MustCompile(`is a missing but (?:already registered|locked) worktree`)
	worktreeBranchInUseRe = regexp.MustCompile(`'(.*)' is already (?:checked out|used by worktree) at '(.*)'`)
	// worktreeAddProgressRe matches the lines git prints itself while it adds a worktree, which leaves those of the hook.
	worktreeAddProgressRe = regexp.MustCompile(`(?m)^(?:Preparing worktree|HEAD is now at|branch '.*' set up to track) ?.*\n?`)
)

// addWorktree runs git worktree add with args, which make dir a worktree on branch. When it fails, what it created is removed again, and so is branch when newBranch says that it did not exist before this creation. A directory or a branch that was there already stays.
func (s *Service) addWorktree(ctx context.Context, repoRoot, dir, branch string, newBranch bool, args ...string) error {
	if !filepath.IsAbs(dir) {
		// git reads a relative path from the directory it runs in.
		dir = filepath.Join(repoRoot, dir)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	const stopped = "creating the worktree was stopped before it finished"
	if err := ctx.Err(); err != nil {
		return s.worktreeAddFailed(ctx, repoRoot, branch, newBranch, &WorktreeAddError{Message: stopped, Err: err})
	}
	dirTaken := "the folder " + dir + " already exists"
	before, statErr := os.Stat(dir)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return s.worktreeAddFailed(ctx, repoRoot, branch, newBranch, &WorktreeAddError{Message: statErr.Error(), Err: statErr})
	}
	if entries, err := os.ReadDir(dir); statErr == nil && (err != nil || len(entries) > 0) {
		// git would notice only after it had created the branch.
		return s.worktreeAddFailed(ctx, repoRoot, branch, newBranch, &WorktreeAddError{Message: dirTaken, Err: fs.ErrExist})
	}

	actx, cancel := context.WithTimeout(ctx, worktreeAddTimeout)
	defer cancel()
	gitErr := runWorktreeAdd(actx, repoRoot, args...)
	// Sessions that start together add their worktrees at the same time, and git gives up when it meets the unfinished record of another one.
	for attempt := 1; gitErr != nil && gitErr.halfWrittenWorktree() && waitForOtherGit(actx, attempt); attempt++ {
		if err := s.discardWorktree(ctx, repoRoot, dir, before); err != nil {
			break
		}
		if newBranch && slices.Contains(args, "-b") && localBranchExists(ctx, repoRoot, branch) {
			if _, err := runGit(ctx, repoRoot, "branch", "-D", "--", branch); err != nil {
				break
			}
		}
		gitErr = runWorktreeAdd(actx, repoRoot, args...)
	}
	if gitErr == nil {
		return nil
	}
	failed := &WorktreeAddError{Message: gitErr.Error(), Err: gitErr}
	output := gitErr.output()
	// refused is set when git did not get as far as the directory, so nothing at dir is ours.
	refused := false
	switch {
	case ctx.Err() != nil:
		failed.Message, failed.Err = stopped, ctx.Err()
	case actx.Err() != nil:
		failed.Message, failed.Err = fmt.Sprintf("creating the worktree took longer than %.0f minutes and was stopped", worktreeAddTimeout.Minutes()), actx.Err()
	case worktreeBranchTakenRe.MatchString(output):
		// The branch appeared after the caller looked, so it belongs to someone else.
		refused, newBranch = true, false
	case worktreeDirTakenRe.MatchString(output):
		refused, failed.Message = true, dirTaken
	case worktreeRegisteredRe.MatchString(output):
		refused = true
	case worktreeBranchInUseRe.MatchString(output):
		m := worktreeBranchInUseRe.FindStringSubmatch(output)
		refused, failed.Message = true, fmt.Sprintf("branch %s is already checked out in %s", m[1], m[2])
	default:
		// git itself takes back a worktree whose checkout failed, so one that is there failed in the hook, which runs last.
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			failed.Message = "the repository's post-checkout hook failed"
			if tail, _ := tailLog(strings.TrimSpace(worktreeAddProgressRe.ReplaceAllString(output, ""))); tail != "" {
				failed.Message += ": " + tail
			}
		}
	}
	if !refused {
		if err := s.discardWorktree(ctx, repoRoot, dir, before); err != nil {
			s.Log.Warn("a worktree that could not be created was not removed completely", "dir", dir, "err", err)
			failed.Left = true
			failed.Message += "; some of its files may be left in " + dir
		}
	}
	return s.worktreeAddFailed(ctx, repoRoot, branch, newBranch, failed)
}

// branchMissing reports that branch does not exist. It is false as well when git could not tell, because a branch is deleted on the strength of it.
func branchMissing(ctx context.Context, repoRoot, branch string) bool {
	_, err := runGit(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

// worktreeAddFailed removes the branch this creation made and returns failed.
func (s *Service) worktreeAddFailed(ctx context.Context, repoRoot, branch string, newBranch bool, failed *WorktreeAddError) error {
	ctx = context.WithoutCancel(ctx)
	if newBranch && localBranchExists(ctx, repoRoot, branch) {
		if _, err := runGit(ctx, repoRoot, "branch", "-D", "--", branch); err != nil {
			s.Log.Warn("the branch of a worktree that could not be created was not removed", "branch", branch, "err", err)
			failed.Left = true
		}
	}
	return failed
}

// discardWorktree removes the worktree at dir and git's record of it. before describes the empty directory that was there first, which is put back.
func (s *Service) discardWorktree(ctx context.Context, repoRoot, dir string, before fs.FileInfo) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	// git locks a worktree while it adds it, which only a second --force overrides.
	_, err := runGit(context.WithoutCancel(ctx), repoRoot, "worktree", "remove", "--force", "--force", dir)
	if err != nil && !strings.Contains(err.Error(), "is not a working tree") {
		return err
	}
	if before != nil {
		return os.Mkdir(dir, before.Mode().Perm())
	}
	return nil
}

// runWorktreeAdd is runGit for git worktree add. It runs git once, because by the time a hook meets a taken index.lock the worktree exists and git would refuse to add it again; addWorktree cleans up before it tries again. Nobody is there to answer a prompt of an LFS download or a hook.
func runWorktreeAdd(ctx context.Context, repoRoot string, args ...string) *gitCmdError {
	_, err := execGit(ctx, repoRoot, unattendedGitEnv(ctx, repoRoot), append([]string{"worktree", "add"}, args...)...)
	return err
}
