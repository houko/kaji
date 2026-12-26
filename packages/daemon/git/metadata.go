//go:build !js

package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DiffStat summarizes one changed file for metadata generation prompts.
type DiffStat struct {
	Path      string
	Change    string // "A", "D" or "M"
	Additions int
	Deletions int
}

// MetadataDiff is a file list plus unified patch text describing a set of changes.
type MetadataDiff struct {
	Files []DiffStat
	Patch string
}

// maxUntrackedPatchBytes is the largest untracked file whose content PendingCommitDiff includes in the patch.
const maxUntrackedPatchBytes = 1 << 20

// PendingCommitDiff describes what a commit in cwd would contain: the staged changes when anything is staged, otherwise every uncommitted change including untracked files.
func (s *Service) PendingCommitDiff(ctx context.Context, cwd string) (MetadataDiff, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return MetadataDiff{}, fmt.Errorf("%s is not a git repository", cwd)
	}
	staged, err := diffStats(ctx, cwd, "--cached")
	if err != nil {
		return MetadataDiff{}, err
	}
	if len(staged) > 0 {
		patch, err := runGit(ctx, cwd, append([]string{"diff", "--cached"}, patchFlags...)...)
		if err != nil {
			return MetadataDiff{}, err
		}
		return MetadataDiff{Files: staged, Patch: patch}, nil
	}
	files, err := diffStats(ctx, cwd)
	if err != nil {
		return MetadataDiff{}, err
	}
	patch, err := runGit(ctx, cwd, append([]string{"diff"}, patchFlags...)...)
	if err != nil {
		return MetadataDiff{}, err
	}
	var b strings.Builder
	b.WriteString(patch)
	untracked, _ := runGit(ctx, cwd, "ls-files", "--others", "--exclude-standard", "-z")
	for _, rel := range nulList(untracked) {
		// Large untracked files (logs, dumps, build output that is not ignored) are listed without a patch so they are never read into memory whole; the prompt truncates patches far below this size anyway.
		if info, err := os.Stat(filepath.Join(cwd, rel)); err != nil || info.Size() > maxUntrackedPatchBytes || s.ownFile(cwd, filepath.Join(cwd, rel)) {
			files = append(files, DiffStat{Path: rel, Change: "A"})
			continue
		}
		// git diff --no-index exits 1 when the files differ, which is always the case here; its stdout is still the patch.
		filePatch, _ := runGit(ctx, cwd, append(append([]string{"diff", "--no-index"}, patchFlags...), "--", os.DevNull, rel)...)
		b.WriteString(filePatch)
		files = append(files, DiffStat{Path: rel, Change: "A", Additions: countAddedLines(filePatch)})
	}
	return MetadataDiff{Files: files, Patch: b.String()}, nil
}

// BranchDiff describes the changes on HEAD since it diverged from baseRef, the default branch when baseRef is empty.
func (s *Service) BranchDiff(ctx context.Context, cwd, baseRef string) (MetadataDiff, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return MetadataDiff{}, fmt.Errorf("%s is not a git repository", cwd)
	}
	if baseRef == "" {
		baseRef = s.DefaultBranch(ctx, cwd)
	}
	// Without a common history the base tip itself is compared.
	if point, err := s.branchPoint(ctx, cwd, baseRef); err == nil {
		baseRef = point
	} else {
		baseRef = s.branchRef(ctx, cwd, baseRef)
	}
	// Both sides are named so uncommitted working tree changes stay out.
	rangeArgs := []string{baseRef, "HEAD"}
	files, err := diffStats(ctx, cwd, rangeArgs...)
	if err != nil {
		return MetadataDiff{}, err
	}
	patch, err := runGit(ctx, cwd, append(append([]string{"diff"}, patchFlags...), rangeArgs...)...)
	if err != nil {
		return MetadataDiff{}, err
	}
	return MetadataDiff{Files: files, Patch: patch}, nil
}

// countAddedLines counts "+" lines inside the hunks of a unified patch, skipping the "+++" file header.
func countAddedLines(patch string) int {
	n := 0
	inHunk := false
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case strings.HasPrefix(line, "diff --git"):
			inHunk = false
		case inHunk && strings.HasPrefix(line, "+"):
			n++
		}
	}
	return n
}

// diffStats reads file statuses and line counts in a single `git diff --raw --numstat --no-renames -z` call.
func diffStats(ctx context.Context, cwd string, args ...string) ([]DiffStat, error) {
	out, err := runGit(ctx, cwd, append([]string{"--no-optional-locks", "diff", "--raw", "--numstat", "--no-renames", "-z"}, args...)...)
	if err != nil {
		return nil, err
	}
	files, counts := parseRawAndNumstatZ(out, false)
	outStats := make([]DiffStat, 0, len(files))
	for _, f := range files {
		change := "M"
		switch f.Status {
		case diffStatusAdded:
			change = "A"
		case diffStatusDeleted:
			change = "D"
		}
		c := counts[f.Path]
		outStats = append(outStats, DiffStat{Path: f.Path, Change: change, Additions: c.add, Deletions: c.del})
	}
	return outStats, nil
}

// HasStagedChanges reports whether the index differs from HEAD, i.e. whether `git commit` has anything to record.
func (s *Service) HasStagedChanges(ctx context.Context, cwd string) bool {
	// --quiet exits 1 when there are differences; any other failure (not a repository) also yields an error, so check the repository first.
	if !s.IsGitRepo(ctx, cwd) {
		return false
	}
	_, err := runGit(ctx, cwd, "diff", "--cached", "--quiet")
	return err != nil
}

// LocalBranchExists reports whether refs/heads/<name> exists.
func (s *Service) LocalBranchExists(ctx context.Context, cwd, name string) bool {
	_, err := runGit(ctx, cwd, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// RenameCurrentBranch renames the checked-out branch to name.
func (s *Service) RenameCurrentBranch(ctx context.Context, cwd, name string) error {
	if err := ValidateBranchSlug(name); err != nil {
		return err
	}
	ctx, cancel := withMutationTimeout(ctx)
	defer cancel()
	_, err := runGit(ctx, cwd, "branch", "-m", name)
	return err
}
