//go:build !js

package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorktreeDirForSlug returns the managed worktree directory for a caller-chosen slug, using the same sibling layout as CreateWorktree's default.
func WorktreeDirForSlug(repoRoot, slug string) string {
	return filepath.Join(filepath.Dir(repoRoot), filepath.Base(repoRoot)+"-wt-"+sanitizeSlug(slug))
}

// FetchPullRequestHead fetches the head of pull request (GitHub) or merge request (GitLab) number into a local branch and returns that branch name. An empty branch defaults to pr-<number>.
func (s *Service) FetchPullRequestHead(ctx context.Context, repoRoot string, number int, branch string) (string, error) {
	if number <= 0 {
		return "", fmt.Errorf("invalid pull request number %d", number)
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = "pr-" + strconv.Itoa(number)
	}
	n := strconv.Itoa(number)
	refs := []string{"pull/" + n + "/head", "merge-requests/" + n + "/head"}
	var lastErr error
	for _, ref := range refs {
		if _, err := runGit(ctx, repoRoot, "fetch", "origin", "+"+ref+":refs/heads/"+branch); err != nil {
			lastErr = err
			continue
		}
		return branch, nil
	}
	return "", fmt.Errorf("fetch pull request #%d: %w", number, lastErr)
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
	st := s.LocalStatus(ctx, cwd, baseBranch)
	out := WorktreeCleanupState{Status: st}
	if !st.IsGitRepo {
		return out
	}
	args := []string{"--no-optional-locks", "rev-list", "--count", "HEAD", "--not", "--remotes"}
	if st.BaseBranch != "" {
		if _, err := runGit(ctx, cwd, "rev-parse", "--verify", "--quiet", st.BaseBranch+"^{commit}"); err == nil {
			args = append(args, st.BaseBranch)
		}
	}
	countOut, err := runGit(ctx, cwd, args...)
	if err != nil {
		return out
	}
	n, err := strconv.Atoi(strings.TrimSpace(countOut))
	if err != nil {
		return out
	}
	out.Unpushed = n
	if upstream, err := runGit(ctx, cwd, "for-each-ref", "--format=%(upstream:track)", "refs/heads/"+st.Branch); err == nil {
		out.UpstreamGone = strings.Contains(upstream, "[gone]")
	}
	out.Known = true
	return out
}

// DeleteMergedBranch deletes a local branch with `git branch -d`, which git refuses when the branch is not merged into its upstream or HEAD; the error then carries git's reason and the branch stays.
func (s *Service) DeleteMergedBranch(ctx context.Context, repoRoot, branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	_, err := runGit(ctx, repoRoot, "branch", "-d", "--", branch)
	return err
}

// ForceDeleteBranch deletes a local branch with `git branch -D`, discarding commits only it holds; git still refuses a branch checked out in a worktree.
func (s *Service) ForceDeleteBranch(ctx context.Context, repoRoot, branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	_, err := runGit(ctx, repoRoot, "branch", "-D", "--", branch)
	return err
}
