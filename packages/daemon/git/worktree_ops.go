//go:build !js

package git

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorktreeDirForSlug returns the managed worktree directory for a caller-chosen slug, using the same sibling layout as CreateWorktree's default.
func WorktreeDirForSlug(repoRoot, slug string) string {
	return filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-wt-"+sanitizeSlug(slug))
}

// FetchPullRequestHead fetches the head of pull request (GitHub) or merge request (GitLab) number from origin into a new local branch and returns that branch's name and the forge whose refs have the head. An empty branch defaults to pr-<number>, and a name that is taken gets a number, so no existing branch is moved.
func (s *Service) FetchPullRequestHead(ctx context.Context, repoRoot string, number int, branch string) (name, forge string, err error) {
	if number <= 0 {
		return "", "", fmt.Errorf("invalid pull request number %d", number)
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "pr-" + strconv.Itoa(number)
	}
	if err := validateBranchName(ctx, repoRoot, branch); err != nil {
		return "", "", err
	}
	if branch, err = resolveUniqueLocalBranchName(ctx, repoRoot, branch); err != nil {
		return "", "", err
	}
	var lastErr error
	for _, ref := range []struct{ forge, path string }{{"github", "pull"}, {"gitlab", "merge-requests"}} {
		if _, lastErr = fetchFirstAvailableRef(ctx, repoRoot, []string{"origin"}, fmt.Sprintf("refs/%s/%d/head", ref.path, number), "refs/heads/"+branch); lastErr == nil {
			return branch, ref.forge, nil
		}
	}
	return "", "", fmt.Errorf("fetch pull request #%d: %w", number, lastErr)
}

// WorktreeCleanupState is the local git evidence workspace cleanup reads before removing a worktree.
type WorktreeCleanupState struct {
	Status protocol.CheckoutStatus
	// Unpushed counts commits on HEAD that no remote-tracking branch and not the base branch contains, so a merged or pushed branch reads 0 and a never-pushed one counts its own commits.
	Unpushed int
	// UpstreamGone is true when the branch tracks a remote branch that no longer exists.
	UpstreamGone bool
	// Known is false when git could not be read, which cleanup treats as unsafe.
	Known bool
}

// WorktreeCleanupState reads the checkout status (without the forge lookup), the unpushed commit count and whether the upstream branch is gone.
func (s *Service) WorktreeCleanupState(ctx context.Context, cwd, baseBranch string) WorktreeCleanupState {
	if ctx.Err() != nil {
		return s.worktreeCleanupStateUncached(ctx, cwd, baseBranch)
	}
	key := filepath.Clean(cwd) + "\x00" + baseBranch
	runCtx := context.WithoutCancel(ctx)
	ch := s.cleanupFlight.DoChan(key, func() (any, error) {
		return s.worktreeCleanupStateUncached(runCtx, cwd, baseBranch), nil
	})
	select {
	case res := <-ch:
		out := res.Val.(WorktreeCleanupState)
		out.Status.Cwd = cwd
		if len(out.Status.ConflictFiles) > 0 {
			out.Status.ConflictFiles = slices.Clone(out.Status.ConflictFiles)
		}
		return out
	case <-ctx.Done():
		return WorktreeCleanupState{Status: protocol.CheckoutStatus{Cwd: cwd, UpdatedAt: time.Now().UTC()}}
	}
}

func (s *Service) worktreeCleanupStateUncached(ctx context.Context, cwd, baseBranch string) WorktreeCleanupState {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return WorktreeCleanupState{Status: protocol.CheckoutStatus{Cwd: cwd, UpdatedAt: time.Now().UTC()}}
	}
	resolvedBase := baseBranch
	if resolvedBase == "" {
		if b, directOK := readDirectDefaultBranch(layout); directOK {
			resolvedBase = b
		} else {
			resolvedBase = s.defaultBranchViaGit(ctx, cwd)
		}
	}

	args := []string{"--no-optional-locks", "rev-list", "--count", "HEAD", "--not", "--remotes"}
	if resolvedBase != "" {
		base := s.branchRef(ctx, cwd, resolvedBase)
		if strings.HasPrefix(base, "refs/heads/") || s.resolvesToCommit(ctx, cwd, base) {
			args = append(args, base)
		}
	}

	// Run localStatus and rev-list --count concurrently since resolvedBase is already known.
	var (
		st       protocol.CheckoutStatus
		readErr  error
		countOut string
		countErr error
		wg       sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		st, readErr = s.localStatus(ctx, cwd, resolvedBase)
	}()
	go func() {
		defer wg.Done()
		countOut, countErr = runGit(ctx, cwd, args...)
	}()
	wg.Wait()

	out := WorktreeCleanupState{Status: st}
	if !st.IsGitRepo || readErr != nil || countErr != nil {
		return out
	}
	n, err := strconv.Atoi(strings.TrimSpace(countOut))
	if err != nil {
		return out
	}
	out.Unpushed = n
	if st.Upstream != "" && st.Branch != "" && st.Branch != "(detached)" {
		if upstreamOut, upstreamErr := runGit(ctx, cwd, "--no-optional-locks", "for-each-ref", "--format=%(upstream:track)", "refs/heads/"+st.Branch); upstreamErr == nil {
			out.UpstreamGone = strings.Contains(upstreamOut, "[gone]")
		}
	}
	out.Known = true
	return out
}

// DeleteMergedBranch deletes a local branch with `git branch -d`, which git refuses when the branch is not merged into its upstream or HEAD; the error then carries git's reason and the branch stays.
func (s *Service) DeleteMergedBranch(ctx context.Context, repoRoot, branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	_, err := runGit(ctx, repoRoot, "branch", "-d", "--", branch)
	return err
}

// ForceDeleteBranch deletes a local branch with `git branch -D`, discarding commits only it holds; git still refuses a branch checked out in a worktree.
func (s *Service) ForceDeleteBranch(ctx context.Context, repoRoot, branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	_, err := runGit(ctx, repoRoot, "branch", "-D", "--", branch)
	return err
}
