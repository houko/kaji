//go:build !js

package git

import (
	"os"
	"path/filepath"
	"strconv"
)

// SanitizeBranchSlug turns a branch name into the slug used in default worktree directory names.
func SanitizeBranchSlug(branch string) string { return sanitizeSlug(branch) }

// WorktreeDir is where a worktree goes when no target directory is given, for a branch or a slug the caller chose: beside its repository, or in WorktreeRoot when that is set. Repositories of the same name share that folder, so a name that is taken there gets a number.
func (s *Service) WorktreeDir(repoRoot, name string) string {
	base := filepath.Base(repoRoot) + "-wt-" + sanitizeSlug(name)
	root := ""
	if s.WorktreeRoot != nil {
		root = s.WorktreeRoot()
	}
	if root == "" {
		return filepath.Join(filepath.Dir(repoRoot), base)
	}
	dir := filepath.Join(root, base)
	for n := 2; ; n++ {
		if _, err := os.Lstat(dir); err != nil {
			return dir
		}
		dir = filepath.Join(root, base+"-"+strconv.Itoa(n))
	}
}
