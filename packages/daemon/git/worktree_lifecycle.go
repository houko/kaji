//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// PruneWorktrees drops registrations of worktrees whose directories were deleted, so the same path can be added again.
func (s *Service) PruneWorktrees(ctx context.Context, repoRoot string) error {
	_, err := runGit(ctx, repoRoot, "worktree", "prune")
	return err
}

// RestorePartialWorktree makes what a removal that failed with a *PartialRemovalError left at worktreeDir a whole worktree again, on branch as CreateWorktree would add it unless git still knows the worktree. Every file that is still there stays as it is, and the tracked files that are gone are checked out. It goes on without its client, and after a failure it can be called again.
func (s *Service) RestorePartialWorktree(ctx context.Context, repoRoot, branch, baseBranch, worktreeDir string) error {
	if fi, err := os.Lstat(filepath.Join(worktreeDir, ".git")); err == nil && fi.IsDir() {
		return fmt.Errorf("%s is a repository, not a worktree", worktreeDir)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), worktreeAddTimeout)
	defer cancel()
	// A record whose worktree lost its .git file is of no use, and would keep the branch taken.
	if err := s.PruneWorktrees(ctx, repoRoot); err != nil {
		return err
	}
	known, err := s.knowsWorktree(ctx, repoRoot, worktreeDir)
	if err != nil {
		return err
	}
	if !known {
		if err := s.reattachWorktree(ctx, repoRoot, branch, baseBranch, worktreeDir); err != nil {
			return err
		}
	}
	gone, err := runGit(ctx, worktreeDir, "ls-files", "-z", "--deleted")
	if err != nil || gone == "" {
		return err
	}
	// Without --force it writes over nothing.
	cmd := exec.CommandContext(ctx, "git", "checkout-index", "-u", "-z", "--stdin")
	cmd.Dir = worktreeDir
	cmd.Env = gitEnv()
	cmd.Stdin = strings.NewReader(gone)
	cmd.WaitDelay = gitGrace
	stopWithChildren(cmd)
	if out, err := cmd.CombinedOutput(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("checking out the deleted files: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// knowsWorktree reports whether git has a record of a worktree at dir. The .git file there does not tell: git reuses the name of a record it dropped.
func (s *Service) knowsWorktree(ctx context.Context, repoRoot, dir string) (bool, error) {
	entries, err := s.ListWorktrees(ctx, repoRoot)
	return slices.ContainsFunc(entries, func(e protocol.WorktreeEntry) bool { return samePath(e.Path, dir) }), err
}

// reattachWorktree makes the files at worktreeDir, which git has no record of, a worktree on branch without touching them. git adds a worktree to an empty directory only, so it adds one without files beside this one, whose .git file then moves over.
func (s *Service) reattachWorktree(ctx context.Context, repoRoot, branch, baseBranch, worktreeDir string) (err error) {
	holder, err := os.MkdirTemp(filepath.Dir(worktreeDir), ".kaji-restore-")
	if err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(holder)
		if err != nil {
			_ = s.PruneWorktrees(context.WithoutCancel(ctx), repoRoot)
		}
	}()
	// git names its record after the last part of the path.
	empty := filepath.Join(holder, filepath.Base(worktreeDir))
	if _, err := s.AddWorktree(ctx, repoRoot, branch, s.WorktreeStart(ctx, repoRoot, branch, baseBranch), empty, "--no-checkout"); err != nil {
		return err
	}
	if _, err := runGit(ctx, empty, "read-tree", "HEAD"); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(empty, ".git"), filepath.Join(worktreeDir, ".git")); err != nil {
		return err
	}
	// It goes over every worktree of the repository and fails for a broken one too, so what counts is whether git knows this one now.
	_, repairErr := runGit(ctx, repoRoot, "worktree", "repair", worktreeDir)
	known, err := s.knowsWorktree(ctx, repoRoot, worktreeDir)
	if err == nil && !known {
		err = errors.Join(fmt.Errorf("git does not take %s back as a worktree", worktreeDir), repairErr)
	}
	return err
}
