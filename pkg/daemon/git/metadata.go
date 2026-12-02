//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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

// maxUntrackedPatchBytes is the largest untracked file whose content CommitDiff includes in the patch.
const maxUntrackedPatchBytes = 1 << 20

// CommitDiff describes what a commit in cwd would contain: the staged changes when anything is staged, otherwise every uncommitted change including untracked files.
func (s *Service) CommitDiff(ctx context.Context, cwd string) (MetadataDiff, error) {
	if !s.IsGitRepo(ctx, cwd) {
		return MetadataDiff{}, fmt.Errorf("%s is not a git repository", cwd)
	}
	staged, err := diffStats(ctx, cwd, "--cached")
	if err != nil {
		return MetadataDiff{}, err
	}
	if len(staged) > 0 {
		patch, err := runGit(ctx, cwd, "diff", "--cached")
		if err != nil {
			return MetadataDiff{}, err
		}
		return MetadataDiff{Files: staged, Patch: patch}, nil
	}
	files, err := diffStats(ctx, cwd)
	if err != nil {
		return MetadataDiff{}, err
	}
	patch, err := runGit(ctx, cwd, "diff")
	if err != nil {
		return MetadataDiff{}, err
	}
	var b strings.Builder
	b.WriteString(patch)
	untracked, _ := runGit(ctx, cwd, "ls-files", "--others", "--exclude-standard")
	for _, rel := range strings.Split(strings.TrimSpace(untracked), "\n") {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			continue
		}
		// Large untracked files (logs, dumps, build output that is not ignored) are listed without a patch so they are never read into memory whole; the prompt truncates patches far below this size anyway.
		if info, err := os.Stat(filepath.Join(cwd, rel)); err != nil || info.Size() > maxUntrackedPatchBytes {
			files = append(files, DiffStat{Path: rel, Change: "A"})
			continue
		}
		// git diff --no-index exits 1 when the files differ, which is always the case here; its stdout is still the patch.
		filePatch, _ := runGit(ctx, cwd, "diff", "--no-index", "--", os.DevNull, rel)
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
	rangeArgs := []string{baseRef + "...HEAD"}
	files, err := diffStats(ctx, cwd, rangeArgs...)
	if err != nil {
		// No merge base: compare the base tip with HEAD directly. Both refs are named so uncommitted working tree changes stay out, as in the merge-base case.
		rangeArgs = []string{baseRef, "HEAD"}
		if files, err = diffStats(ctx, cwd, rangeArgs...); err != nil {
			return MetadataDiff{}, err
		}
	}
	patch, err := runGit(ctx, cwd, append([]string{"diff"}, rangeArgs...)...)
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

// diffStats merges `git diff --name-status` and `--numstat` for the same arguments.
func diffStats(ctx context.Context, cwd string, args ...string) ([]DiffStat, error) {
	nameStatus, err := runGit(ctx, cwd, append([]string{"diff", "--name-status", "--no-renames"}, args...)...)
	if err != nil {
		return nil, err
	}
	numstat, err := runGit(ctx, cwd, append([]string{"diff", "--numstat", "--no-renames"}, args...)...)
	if err != nil {
		return nil, err
	}
	counts := make(map[string][2]int)
	for _, line := range strings.Split(strings.TrimSpace(numstat), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		add, _ := strconv.Atoi(parts[0])
		del, _ := strconv.Atoi(parts[1])
		counts[parts[2]] = [2]int{add, del}
	}
	var out []DiffStat
	for _, line := range strings.Split(strings.TrimSpace(nameStatus), "\n") {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 || parts[0] == "" {
			continue
		}
		change := "M"
		switch parts[0][0] {
		case 'A':
			change = "A"
		case 'D':
			change = "D"
		}
		c := counts[parts[1]]
		out = append(out, DiffStat{Path: parts[1], Change: change, Additions: c[0], Deletions: c[1]})
	}
	return out, nil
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

// CurrentBranch returns the checked-out branch name, or "" on a detached HEAD or error.
func (s *Service) CurrentBranch(ctx context.Context, cwd string) string {
	out, err := runGit(ctx, cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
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
	_, err := runGit(ctx, cwd, "branch", "-m", name)
	return err
}

var branchSlugRe = regexp.MustCompile(`^[a-z0-9/-]+$`)

// ValidateBranchSlug enforces the generated branch name contract: 1-100 characters of lowercase letters, digits, hyphens and slashes, no leading or trailing hyphen, and no consecutive hyphens.
func ValidateBranchSlug(name string) error {
	switch {
	case name == "":
		return errors.New("branch name cannot be empty")
	case len(name) > 100:
		return errors.New("branch name too long (max 100 characters)")
	case !branchSlugRe.MatchString(name):
		return errors.New("branch name must contain only lowercase letters, numbers, hyphens, and forward slashes")
	case strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-"):
		return errors.New("branch name cannot start or end with a hyphen")
	case strings.Contains(name, "--"):
		return errors.New("branch name cannot have consecutive hyphens")
	case strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "//"):
		return errors.New("branch name cannot have empty path segments")
	}
	return nil
}
