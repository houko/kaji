//go:build !js

package githost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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
	if s, ok := openScopeDirect(cwd, dir); ok {
		return s, nil
	}
	gitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(gitCtx, "git", args...)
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

// openScopeDirect resolves standard Git repositories and linked worktrees directly from
// the filesystem without spawning git subprocesses, returning (_, false) for non-standard
// layouts (inside .git, bare repos, symlinked .git, core.worktree) so openScope falls back to git.
func openScopeDirect(cwd, dir string) (*scope, bool) {
	if namesGit(dir) {
		return nil, false
	}
	// Walk upward to find the nearest .git directory or gitfile.
	cur := dir
	var toplevel, gitDir, commonDir string
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.Mode()&fs.ModeSymlink != 0 {
				return nil, false
			}
			if info.IsDir() {
				if _, err := os.Stat(filepath.Join(dotGit, "HEAD")); err != nil {
					return nil, false
				}
				toplevel = cur
				gitDir = dotGit
			} else if info.Mode().IsRegular() && info.Size() <= 64<<10 {
				data, err := os.ReadFile(dotGit)
				if err != nil {
					return nil, false
				}
				target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
				if !ok {
					return nil, false
				}
				target = filepath.FromSlash(strings.TrimSpace(target))
				if !filepath.IsAbs(target) {
					target = filepath.Join(cur, target)
				}
				realGit, err := filepath.EvalSymlinks(target)
				if err != nil {
					return nil, false
				}
				if _, err := os.Stat(filepath.Join(realGit, "HEAD")); err != nil {
					return nil, false
				}
				toplevel = cur
				gitDir = realGit
			} else {
				return nil, false
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil, false
		}
		cur = parent
	}

	// Resolve commondir (linked worktrees store a relative path in <gitdir>/commondir).
	commonDir = gitDir
	if data, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		rel := filepath.FromSlash(strings.TrimSpace(string(data)))
		if rel != "" {
			if !filepath.IsAbs(rel) {
				rel = filepath.Join(gitDir, rel)
			}
			realCommon, err := filepath.EvalSymlinks(rel)
			if err != nil {
				return nil, false
			}
			commonDir = realCommon
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}

	// If config mentions core.worktree, defer to git rev-parse.
	if hasWorktreeConfig(filepath.Join(commonDir, "config")) {
		return nil, false
	}

	s := &scope{
		asked:   cwd,
		cwd:     dir,
		trees:   []string{toplevel},
		gitDirs: []string{gitDir, commonDir},
		aliases: make([]alias, 0, 4),
	}
	s.aliases = append(s.aliases,
		alias{toplevel, toplevel},
		alias{gitDir, gitDir},
	)
	if commonDir != gitDir {
		s.aliases = append(s.aliases, alias{commonDir, commonDir})
	}
	if cleanCwd := filepath.Clean(cwd); cleanCwd != toplevel && within(dir, toplevel) {
		s.aliases = append(s.aliases, alias{cleanCwd, dir})
	}

	addTree := func(named string) {
		named = filepath.Clean(strings.TrimSpace(named))
		if real, err := filepath.EvalSymlinks(named); err == nil {
			if real == toplevel {
				if named != real {
					s.aliases = append(s.aliases, alias{named, real})
				}
				return
			}
			s.trees = append(s.trees, real)
			s.aliases = append(s.aliases, alias{named, real}, alias{real, real})
		}
	}

	// Main worktree (when cwd is a linked worktree).
	if filepath.Base(commonDir) == ".git" {
		mainTree := filepath.Dir(commonDir)
		if mainTree != toplevel && ownsTree(commonDir, mainTree) {
			addTree(mainTree)
		}
	}

	// Linked worktrees recorded under <commonDir>/worktrees/*/gitdir.
	wtRoot := filepath.Join(commonDir, "worktrees")
	if entries, err := os.ReadDir(wtRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			gdFile := filepath.Join(wtRoot, entry.Name(), "gitdir")
			data, err := os.ReadFile(gdFile)
			if err != nil {
				continue
			}
			gd := filepath.FromSlash(strings.TrimSpace(string(data)))
			if gd == "" {
				continue
			}
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(wtRoot, entry.Name(), gd)
			}
			tree := filepath.Dir(gd)
			if ownsTree(commonDir, tree) {
				addTree(tree)
			}
		}
	}
	return s, true
}

func hasWorktreeConfig(cfgPath string) bool {
	f, err := os.Open(cfgPath)
	if err != nil {
		return false
	}
	var buf [1024]byte
	total := 0
	for total < len(buf) {
		n, rErr := f.Read(buf[total:])
		total += n
		if rErr == io.EOF {
			_ = f.Close()
			return containsASCIIFold(buf[:total], "worktree")
		}
		if rErr != nil {
			_ = f.Close()
			return false
		}
	}
	_ = f.Close()
	// Config is >= 1KB; read full file to avoid missing a match across the boundary.
	if full, rErr := os.ReadFile(cfgPath); rErr == nil {
		return containsASCIIFold(full, "worktree")
	}
	return false
}

func containsASCIIFold(haystack []byte, needle string) bool {
	n := len(needle)
	if n == 0 || len(haystack) < n {
		return false
	}
	first := needle[0]
	limit := len(haystack) - n
	for i := 0; i <= limit; i++ {
		c := haystack[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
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
	if runtime.GOOS != "windows" && len(dir) > 0 && len(path) >= len(dir) && dir[0] == '/' && path[0] == '/' {
		if !strings.Contains(path, "..") && !strings.Contains(dir, "..") && !strings.Contains(path, "//") && !strings.Contains(dir, "//") {
			if dir == "/" {
				return true
			}
			d := dir
			if d[len(d)-1] == '/' {
				d = d[:len(d)-1]
			}
			if len(path) == len(d) {
				return path == d
			}
			if len(path) > len(d) && path[len(d)] == '/' && path[:len(d)] == d {
				return true
			}
			return false
		}
	}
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
	s := filepath.ToSlash(real)
	for i := 0; i < len(s); {
		slash := strings.IndexByte(s[i:], '/')
		var part string
		if slash < 0 {
			part = s[i:]
			i = len(s)
		} else {
			part = s[i : i+slash]
			i += slash + 1
		}
		// NTFS also knows .git by its short name.
		if len(part) == 4 && part[0] == '.' && (part[1]|0x20) == 'g' && (part[2]|0x20) == 'i' && (part[3]|0x20) == 't' {
			return true
		}
		if len(part) == 5 && (part[0]|0x20) == 'g' && (part[1]|0x20) == 'i' && (part[2]|0x20) == 't' && part[3] == '~' && part[4] == '1' {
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

func isBlockedGitEnvName(name string) bool {
	if len(name) < 7 || (name[0]|0x20) != 'g' || (name[1]|0x20) != 'i' || (name[2]|0x20) != 't' || name[3] != '_' {
		return false
	}
	switch len(name) {
	case 7:
		return strings.EqualFold(name, "GIT_DIR")
	case 10:
		return strings.EqualFold(name, "GIT_PREFIX")
	case 13:
		return strings.EqualFold(name, "GIT_WORK_TREE") || strings.EqualFold(name, "GIT_NAMESPACE")
	case 14:
		return strings.EqualFold(name, "GIT_COMMON_DIR") || strings.EqualFold(name, "GIT_INDEX_FILE")
	case 20:
		return strings.EqualFold(name, "GIT_OBJECT_DIRECTORY")
	default:
		return false
	}
}

// environ is the environment of the daemon's git commands for a client, without the variables that would point them at another repository. It asks nothing on a terminal that nobody sees.
func environ() []string {
	raw := os.Environ()
	env := make([]string, 0, len(raw)+5)
	for _, entry := range raw {
		name, _, _ := strings.Cut(entry, "=")
		if !isBlockedGitEnvName(name) {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_EDITOR=true", "GIT_PAGER=cat", "PAGER=cat")
}
