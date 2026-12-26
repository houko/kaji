//go:build !js

package git

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// folderWorktreesMax is how many repositories a folder may hold for a worktree of each. One with more is a place for projects and not one project.
	folderWorktreesMax = 12
	// What lies beside the repositories is copied up to these limits, which stay below the ones AtRiskLocalFiles compares files within.
	besideFileBytes = 2 << 20
	besideBytes     = 12 << 20
	besideFiles     = 500
)

// FolderWorktreeSources returns the repositories below folder that a worktree of the whole folder consists of, by their paths there. Of a repository and its own worktrees side by side it is the repository, which stands for the others. There are none when folder holds no repository, and an error when it holds more than a worktree is made of, or one without a commit.
func (s *Service) FolderWorktreeSources(ctx context.Context, folder string) ([]string, error) {
	list, err := s.FolderRepositories(ctx, folder, true)
	if err != nil || len(list.Repositories) == 0 {
		return nil, err
	}
	if list.Incomplete || len(list.Repositories) > folderWorktreesMax {
		return nil, fmt.Errorf("%s holds more repositories than the %d that Kaji makes a worktree of together; choose one of them", folder, folderWorktreesMax)
	}
	slices.SortStableFunc(list.Repositories, func(a, b protocol.FolderRepository) int {
		linked := func(r protocol.FolderRepository) int {
			if fi, err := os.Lstat(filepath.Join(folder, filepath.FromSlash(r.Path), ".git")); err == nil && fi.IsDir() {
				return 0
			}
			return 1
		}
		return linked(a) - linked(b)
	})
	var out []string
	seen := map[string]bool{}
	for _, r := range list.Repositories {
		dir := filepath.Join(folder, filepath.FromSlash(r.Path))
		common, err := runGit(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return nil, err
		}
		if common = strings.TrimSpace(common); seen[common] {
			continue
		}
		seen[common] = true
		if !s.resolvesToCommit(ctx, dir, "HEAD") {
			return nil, fmt.Errorf("the repository %s has no commit yet, which a worktree needs", r.Path)
		}
		out = append(out, r.Path)
	}
	slices.Sort(out)
	return out, nil
}

// HasBranch reports whether the repository at repoRoot has the branch name, or knows that origin has it.
func (s *Service) HasBranch(ctx context.Context, repoRoot, name string) bool {
	return s.refExists(ctx, repoRoot, "refs/heads/"+name) || s.refExists(ctx, repoRoot, "refs/remotes/origin/"+name)
}

// eachBeside calls visit for what lies beside the repositories repos below folder: an entry that holds none of them as a whole, and those of a folder around one one by one. Dependencies, build output and disposable files are passed over.
func eachBeside(folder string, repos []string, visit func(rel string, e os.DirEntry) error) error {
	var walk func(at string) error
	walk = func(at string) error {
		target := folder
		if at != "" {
			target = filepath.Join(folder, filepath.FromSlash(at))
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			rel := name
			if at != "" {
				rel = at + "/" + name
			}
			switch {
			case slices.Contains(repos, rel) || isRegenerableEntry(name, e.IsDir()):
			case slices.ContainsFunc(repos, func(r string) bool { return len(r) > len(rel) && r[len(rel)] == '/' && strings.HasPrefix(r, rel) }):
				err = walk(rel)
			default:
				err = visit(rel, e)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return walk("")
}

// CopyBeside copies what lies beside the repositories repos of folder to dir, such as instructions for agents, a compose file or a Makefile. It leaves out folders with a repository in them and what is too large for a copy, and returns what it left out.
func (s *Service) CopyBeside(ctx context.Context, folder, dir string, repos []string) (left []string, err error) {
	var bytes int64
	files := 0
	links := map[string]string{}
	err = eachBeside(folder, repos, func(rel string, _ os.DirEntry) error {
		src := filepath.Join(folder, filepath.FromSlash(rel))
		size, count, ok := s.copySize(ctx, src)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !ok || bytes+size > besideBytes || files+count > besideFiles {
			left = append(left, rel)
			return nil
		}
		bytes, files = bytes+size, files+count
		return copyBeside(folder, src, filepath.Join(dir, filepath.FromSlash(rel)), links)
	})
	for to, src := range links {
		// What a link leads to may have been left out.
		if _, err := os.Stat(to); err == nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(src); err == nil && os.Remove(to) == nil {
			_ = os.Symlink(real, to)
		}
	}
	return left, err
}

// copySize is how much there is to copy at src, and whether it may be copied at all.
func (s *Service) copySize(ctx context.Context, src string) (size int64, files int, ok bool) {
	ok = true
	err := filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != src && isRegenerableEntry(e.Name(), e.IsDir()) {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if e.Name() == ".git" || s.ownFile(src, p) {
			ok = false
			return filepath.SkipAll
		}
		if files++; e.Type().IsRegular() {
			info, err := e.Info()
			if err != nil {
				return err
			}
			size += info.Size()
			ok = info.Size() <= besideFileBytes
		}
		if !ok || size > besideBytes || files > besideFiles {
			ok = false
			return filepath.SkipAll
		}
		return nil
	})
	return size, files, ok && err == nil
}

// copyBeside copies the file, link or folder at src in folder to dst, and leaves what is there already as it is. A link to something in folder leads to its copy, and any other to where it did. The links it makes go into links, with the ones they were made from.
func copyBeside(folder, src, dst string, links map[string]string) error {
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		if _, err := os.Lstat(to); err == nil && !e.IsDir() {
			return nil
		}
		switch {
		case p != src && isRegenerableEntry(e.Name(), e.IsDir()):
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		case e.IsDir():
			return os.MkdirAll(to, 0o755)
		case isLinkMode(e.Type()):
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(target) {
				if abs := filepath.Join(filepath.Dir(p), target); !within(folder, abs) {
					target = abs
				}
			}
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			// Without the right to make links, as on many Windows computers, the folder does without this one.
			if os.Symlink(target, to) == nil {
				links[to] = p
			}
			return nil
		case e.Type().IsRegular():
			return copyFileRegular(p, to)
		}
		return nil
	})
}

// BesideAtRisk lists what lies beside the worktrees repos in dir and has no identical copy in folder, where dir was made from. A repository among it always counts.
func (s *Service) BesideAtRisk(ctx context.Context, dir, folder string, repos []string) protocol.AtRiskLocalFiles {
	ctx, cancel := context.WithTimeout(ctx, defaultAtRiskBudget.Deadline)
	defer cancel()
	scan := &atRiskScan{ctx: ctx, budget: defaultAtRiskBudget, realWT: realPath(dir), mainExists: true}
	scan.own = func(p string) bool { return s.ownFile(dir, p) || s.ownFile(folder, p) }
	found, incomplete, err := foldersWithGit(ctx, dir, folderSearchLimit, os.ReadDir)
	complete := err == nil && !incomplete
	var unsaved []string
	for _, rel := range found {
		if !slices.Contains(repos, rel) {
			unsaved = append(unsaved, rel+"/")
		}
	}
	err = eachBeside(dir, repos, func(rel string, e os.DirEntry) error {
		if slices.ContainsFunc(unsaved, func(p string) bool { return len(p) > len(rel) && p[len(rel)] == '/' && strings.HasPrefix(p, rel) }) {
			return nil
		}
		switch scan.entry(filepath.Join(dir, filepath.FromSlash(rel)), filepath.Join(folder, filepath.FromSlash(rel))) {
		case verdictUnsaved:
			if e.IsDir() {
				rel += "/"
			}
			unsaved = append(unsaved, rel)
		case verdictUnknown:
			complete = false
		}
		return nil
	})
	return summarizeAtRisk(unsaved, complete && err == nil)
}

// BelowAtRisk is files with the paths of the worktree at rel in a folder as they are in that folder, added to all.
func BelowAtRisk(all protocol.AtRiskLocalFiles, rel string, files protocol.AtRiskLocalFiles) protocol.AtRiskLocalFiles {
	for _, p := range files.Unsaved {
		if len(all.Unsaved) < maxReturnedAtRiskPaths {
			all.Unsaved = append(all.Unsaved, rel+"/"+p)
		}
	}
	all.Total += files.Total
	all.Unknown = all.Unknown || files.Unknown
	return all
}
