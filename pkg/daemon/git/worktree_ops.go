//go:build !js

package git

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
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
