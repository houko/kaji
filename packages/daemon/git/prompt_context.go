//go:build !js

package git

import (
	"cmp"
	"context"
	"sync"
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
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return PromptContext{}
	}
	pc := PromptContext{Base: baseBranch}
	if pc.Base == "" {
		if b, directOK := readDirectDefaultBranch(layout); directOK {
			pc.Base = b
		} else {
			pc.Base = s.defaultBranchViaGit(ctx, cwd)
		}
	}
	if b, directOK := readDirectCurrentBranch(layout); directOK {
		pc.Branch = cmp.Or(b, "HEAD")
	} else {
		pc.Branch = cmp.Or(s.CurrentBranch(ctx, cwd), "HEAD")
	}

	var (
		tracked   []DiffStat
		untracked string
		uErr      error
		wg        sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if point, err := s.branchPoint(ctx, cwd, pc.Base); err == nil {
			pc.MergeBase = point
		}
		since := pc.MergeBase
		if since == "" {
			since = "HEAD"
		}
		tracked, _ = diffStats(ctx, cwd, since)
	}()
	go func() {
		defer wg.Done()
		untracked, uErr = runGit(ctx, cwd, "--no-optional-locks", "ls-files", "--others", "--exclude-standard", "-z")
	}()
	wg.Wait()
	pc.Files = tracked
	if uErr == nil {
		for _, rel := range nulList(untracked) {
			pc.Files = append(pc.Files, DiffStat{Path: rel, Change: "A"})
		}
	}
	return pc
}
