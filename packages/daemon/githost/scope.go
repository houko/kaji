//go:build !js

package githost

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/git"
)

// scope is where one workspace's commands and files may be: its repository's worktrees and git directories.
type scope struct {
	// asked is the workspace's directory as the workspace names it, and cwd where it really is.
	asked, cwd string
	// trees are the worktrees, the workspace's own first, and gitDirs the repository's git directories, all without symbolic links.
	trees, gitDirs []string
	// aliases are the same directories as the client may name them.
	aliases []alias
}

// alias is a directory as named and as it really is.
type alias struct{ named, real string }

// place is a path inside a scope: Rel below the directory Root.
type place struct {
	root, rel string
	// git marks a path in a git directory, which only git itself writes.
	git bool
}

func (p place) path() string { return filepath.Join(p.root, p.rel) }

// openScope reads the repository of the workspace at cwd.
func openScope(ctx context.Context, cwd string) (*scope, error) {
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = dir, environ()
		out, err := cmd.Output()
		return string(out), err
	}
	out, err := git("rev-parse", "--path-format=absolute", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || len(lines) < 3 {
		return nil, errors.New("the workspace is not in a Git repository")
	}
	s := &scope{asked: cwd, cwd: dir}
	add := func(list *[]string, named string) {
		named = filepath.Clean(strings.TrimSpace(named))
		if real, err := filepath.EvalSymlinks(named); err == nil {
			*list = append(*list, real)
			s.aliases = append(s.aliases, alias{named, real}, alias{real, real})
		}
	}
	add(&s.trees, lines[0])
	add(&s.gitDirs, lines[1])
	add(&s.gitDirs, lines[2])
	if len(s.trees) != 1 || len(s.gitDirs) != 2 {
		return nil, errors.New("the workspace's Git repository is incomplete")
	}
	if within(dir, s.trees[0]) {
		s.aliases = append(s.aliases, alias{filepath.Clean(cwd), dir})
	}
	common := s.gitDirs[1]
	// The other worktrees of the repository, which a Git view lists and fast-forwards.
	list, _ := git("worktree", "list", "--porcelain")
	for line := range strings.Lines(list) {
		if tree, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "worktree "); ok && ownsTree(common, tree) {
			add(&s.trees, tree)
		}
	}
	return s, nil
}

// ownsTree reports whether the directory tree is a worktree of the repository at common from its own side too, since the repository's list is a file that can name any directory.
func ownsTree(common, tree string) bool {
	dotGit := filepath.Join(tree, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return false
	}
	if info.IsDir() {
		real, err := filepath.EvalSymlinks(dotGit)
		return err == nil && real == common
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return false
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return false
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return false
	}
	dir = filepath.FromSlash(strings.TrimSpace(dir))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(tree, dir)
	}
	real, err := filepath.EvalSymlinks(dir)
	return err == nil && within(real, filepath.Join(common, "worktrees"))
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// realPath resolves the symbolic links of path's part that exists.
func realPath(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return real, err
	}
	// A link that leads nowhere has no real path below which to create anything.
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a broken link", path)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	if real, err = realPath(parent); err != nil {
		return "", err
	}
	return filepath.Join(real, filepath.Base(path)), nil
}

func errOutside(path string) error {
	return fmt.Errorf("%s is outside the workspace's Git repository", path)
}

// find places path, which must be absolute, in the scope. The place is opened through os.Root, which keeps links from leading out of it; find also refuses those that already do, to say why.
func (s *scope) find(path string) (place, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return place{}, fmt.Errorf("%s is not an absolute path", path)
	}
	// The longest directory holding path wins, so a file below .git is found in the git directory.
	best, length := place{}, -1
	for _, a := range s.aliases {
		if within(path, a.named) && len(a.named) > length {
			rel, err := filepath.Rel(a.named, path)
			if err != nil {
				continue
			}
			best, length = place{root: a.real, rel: rel}, len(a.named)
		}
	}
	if length < 0 {
		return place{}, errOutside(path)
	}
	// The file itself may be a link, which Lstat and Readlink describe; what holds it must be inside.
	dir, err := realPath(filepath.Dir(best.path()))
	if best.rel == "." {
		dir, err = best.root, nil
	}
	if err != nil {
		return place{}, err
	}
	best.git = s.isGit(dir) || s.isGit(best.path())
	if !best.git && !s.isTree(dir) {
		return place{}, errOutside(path)
	}
	return best, nil
}

func (s *scope) isTree(real string) bool {
	for _, tree := range s.trees {
		if within(real, tree) {
			return true
		}
	}
	return false
}

// isGit reports whether real is in a git directory. A component named .git also counts: a submodule's is a link to its git directory, and a repository inside the worktree has its own.
func (s *scope) isGit(real string) bool {
	for _, dir := range s.gitDirs {
		if within(real, dir) {
			return true
		}
	}
	return namesGit(real)
}

func namesGit(real string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(real), "/") {
		// NTFS also knows .git by its short name.
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, "git~1") {
			return true
		}
	}
	return false
}

// dir checks a directory a command would work in and returns its real path.
func (s *scope) dir(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s is not an absolute path", path)
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	if s.isTree(real) || s.isGit(real) && (within(real, s.gitDirs[0]) || within(real, s.gitDirs[1])) {
		return real, nil
	}
	return "", errOutside(path)
}

// newWorktree checks that a new worktree at path, seen from dir, goes beside one the repository has.
func (s *scope) newWorktree(dir, path string) error {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	real, err := realPath(filepath.Clean(path))
	if err != nil {
		return err
	}
	for _, tree := range s.trees {
		if within(real, filepath.Dir(tree)) && !s.isGit(real) {
			return nil
		}
	}
	return fmt.Errorf("a new worktree goes beside the repository's others, and %s is elsewhere", path)
}

// remoteEnv is what a command that talks to a remote needs in addition so that it fails where ssh would ask for a password or a host key. On Windows the question would go to a hidden console and wait there for good. Elsewhere commands have no terminal to ask on, see stopWithChildren.
func remoteEnv(ctx context.Context, goos, dir string) []string {
	if goos != "windows" {
		return nil
	}
	return git.UnattendedSSH(ctx, dir)
}

// environ is the environment of the daemon's git commands for a client, without the variables that would point them at another repository. It asks nothing on a terminal that nobody sees.
func environ() []string {
	raw := os.Environ()
	env := make([]string, 0, len(raw)+5)
	for _, entry := range raw {
		switch name, _, _ := strings.Cut(entry, "="); strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE", "GIT_PREFIX":
		default:
			env = append(env, entry)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "PAGER=cat")
}
