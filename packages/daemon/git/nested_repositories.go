//go:build !js

package git

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxNestedDirectories bounds the search for repositories inside a worktree. A large node_modules has some ten thousand directories.
const maxNestedDirectories = 250_000

// NestedRepositories looks for repositories in the untracked and gitignored folders of worktreeDir whose work would be lost with it. git takes a gitignored folder away with a worktree without a word, even when it holds a repository, so the names of the folders say nothing here: a clone in vendor counts like any other.
func (s *Service) NestedRepositories(ctx context.Context, worktreeDir string) protocol.NestedRepositories {
	return s.nestedRepositories(ctx, worktreeDir, maxNestedDirectories)
}

func (s *Service) nestedRepositories(ctx context.Context, worktreeDir string, maxDirs int) protocol.NestedRepositories {
	found, complete := findRepositories(ctx, worktreeDir, maxDirs)
	out := protocol.NestedRepositories{Unknown: !complete}
	root := realPath(worktreeDir)
	for _, rel := range found {
		switch repositoryWork(ctx, root, filepath.Join(worktreeDir, rel)) {
		case verdictUnsaved:
			out.Unsaved = append(out.Unsaved, filepath.ToSlash(rel))
		case verdictUnknown:
			out.Unreadable = append(out.Unreadable, filepath.ToSlash(rel))
		}
	}
	return out
}

// findRepositories lists the directories below worktreeDir with a .git of their own that worktreeDir does not track, relative to it. It follows no links, since removal only unlinks them. complete is false when something could not be read or there are more than maxDirs directories to look through.
func findRepositories(ctx context.Context, worktreeDir string, maxDirs int) (found []string, complete bool) {
	// Without exclude rules git lists the gitignored folders too, each as one entry.
	listed, err := runGit(ctx, worktreeDir, "--no-optional-locks", "ls-files", "-z", "--others", "--directory")
	if err != nil {
		return nil, false
	}
	var queue []string
	for rel := range strings.SplitSeq(listed, "\x00") {
		if dir, ok := strings.CutSuffix(rel, "/"); ok {
			queue = append(queue, filepath.FromSlash(dir))
		}
	}
	complete = true
	// The folders near the top come first, so the bound cuts off the deepest ones.
	for seen := 0; len(queue) > 0; seen++ {
		if seen >= maxDirs || ctx.Err() != nil {
			return found, false
		}
		rel := queue[0]
		queue = queue[1:]
		sub, repository, err := subdirectories(filepath.Join(worktreeDir, rel))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			complete = false
		}
		if repository {
			found = append(found, rel)
		}
		for _, name := range sub {
			queue = append(queue, filepath.Join(rel, name))
		}
	}
	return found, complete
}

// subdirectories returns the names of the directories in dir and whether it is the top of a repository.
func subdirectories(dir string) (names []string, repository bool, err error) {
	if info, err := os.Lstat(dir); err != nil || isLinkMode(info.Mode()) || !info.IsDir() {
		return nil, false, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	for {
		entries, err := f.ReadDir(256)
		for _, e := range entries {
			switch {
			case e.Name() == ".git":
				repository = true
			case e.IsDir() && !isLinkMode(e.Type()):
				names = append(names, e.Name())
			}
		}
		if errors.Is(err, io.EOF) {
			return names, repository, nil
		}
		if err != nil {
			return names, repository, err
		}
	}
}

// repositoryWork reports whether the repository at dir, inside the worktree at root, has work that is nowhere else: changes, stashes, or commits no remote has. A repository without a remote has all of its commits only there. The commits of a linked worktree whose repository lies outside of root stay with that repository, unless only its HEAD holds them.
func repositoryWork(ctx context.Context, root, dir string) verdict {
	out, err := runGit(ctx, dir, "rev-parse", "--show-toplevel", "--git-common-dir")
	paths := strings.Split(strings.TrimRight(out, "\r\n"), "\n")
	if err != nil || len(paths) != 2 {
		return verdictUnknown
	}
	if !samePath(filepath.FromSlash(paths[0]), dir) {
		// The .git here is damaged, so git answers for the worktree around it.
		return verdictUnknown
	}
	common := filepath.FromSlash(paths[1])
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	own := within(root, realPath(common))

	status, err := runGit(ctx, dir, "--no-optional-locks", "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return verdictUnknown
	}
	if strings.TrimSpace(status) != "" {
		return verdictUnsaved
	}
	args := []string{"rev-list", "--max-count=1"}
	// A repository without a commit has no HEAD to start from.
	if _, err := runGit(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		args = append(args, "HEAD")
	} else if ctx.Err() != nil {
		return verdictUnknown
	}
	if own {
		if _, err := runGit(ctx, dir, "show-ref", "--verify", "--quiet", "refs/stash"); err == nil {
			return verdictUnsaved
		}
		args = append(args, "--branches", "--not", "--remotes")
	} else {
		args = append(args, "--not", "--branches", "--tags", "--remotes")
	}
	commit, err := runGit(ctx, dir, args...)
	switch {
	case err != nil:
		return verdictUnknown
	case strings.TrimSpace(commit) != "":
		return verdictUnsaved
	}
	return verdictSaved
}

// RefuseLosingRepositories fails with a *protocol.NestedRepositoriesError when a repository inside worktreeDir has work that would be lost with it, or when that could not be found out.
func (s *Service) RefuseLosingRepositories(ctx context.Context, worktreeDir string) error {
	if nested := s.NestedRepositories(ctx, worktreeDir); nested.Risky() {
		return &protocol.NestedRepositoriesError{Path: worktreeDir, Repositories: nested}
	}
	return nil
}
