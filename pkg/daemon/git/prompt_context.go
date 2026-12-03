//go:build !js

package git

import (
	"context"
	"strings"
)

// PromptContext is the git state a saved prompt's built-in variables describe.
type PromptContext struct {
	Branch    string
	Base      string
	MergeBase string
	// Files are the changes of the working tree since MergeBase (since HEAD without one), untracked files included.
	Files []DiffStat
}

// PromptContext reads the branch of the checkout at cwd, its base (baseBranch, else the default branch), their merge base and the files changed since it.
func (s *Service) PromptContext(ctx context.Context, cwd, baseBranch string) PromptContext {
	if !s.IsGitRepo(ctx, cwd) {
		return PromptContext{}
	}
	pc := PromptContext{Base: baseBranch}
	if pc.Base == "" {
		pc.Base = s.DefaultBranch(ctx, cwd)
	}
	if out, err := runGit(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		pc.Branch = strings.TrimSpace(out)
	}
	if out, err := runGit(ctx, cwd, "merge-base", pc.Base, "HEAD"); err == nil {
		pc.MergeBase = strings.TrimSpace(out)
	}
	since := pc.MergeBase
	if since == "" {
		since = "HEAD"
	}
	pc.Files, _ = diffStats(ctx, cwd, since)
	if untracked, err := runGit(ctx, cwd, "ls-files", "--others", "--exclude-standard"); err == nil {
		for _, rel := range strings.Split(strings.TrimSpace(untracked), "\n") {
			if rel = strings.TrimSpace(rel); rel != "" {
				pc.Files = append(pc.Files, DiffStat{Path: rel, Change: "A"})
			}
		}
	}
	return pc
}
