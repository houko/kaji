//go:build !js

package fixture

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type gitTemplateEntry struct {
	rel   string
	isDir bool
	mode  fs.FileMode
	data  []byte
}

type gitTemplate struct {
	once    sync.Once
	entries []gitTemplateEntry
	err     error
}

var (
	workRepoTemplate gitTemplate
	bareRepoTemplate gitTemplate
)

const testGitConfigSuffix = "\n[gc]\n\tauto = 0\n\tautoDetach = false\n[maintenance]\n\tautoDetach = false\n[core]\n\tfsync = none\n[commit]\n\tgpgsign = false\n[tag]\n\tgpgsign = false\n"

// FastGitConfigArgs disables background gc/maintenance, fsync, and GPG signing for isolated test repositories.
var fastGitConfigArgs = []string{
	"-c", "gc.auto=0",
	"-c", "gc.autoDetach=false",
	"-c", "maintenance.autoDetach=false",
	"-c", "core.fsync=none",
	"-c", "commit.gpgsign=false",
	"-c", "tag.gpgsign=false",
}

// FastGitCommand prepares an isolated git command with background maintenance, fsync, and GPG signing disabled.
func FastGitCommand(dir string, withAuthor bool, args ...string) *exec.Cmd {
	fullArgs := make([]string, 0, len(fastGitConfigArgs)+len(args))
	fullArgs = append(fullArgs, fastGitConfigArgs...)
	fullArgs = append(fullArgs, args...)
	cmd := exec.Command("git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = fastGitEnv(withAuthor)
	return cmd
}

func fastGitEnv(withAuthor bool) []string {
	env := append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	)
	if withAuthor {
		env = append(env,
			"GIT_AUTHOR_NAME=Kaji",
			"GIT_AUTHOR_EMAIL=kaji@example.com",
			"GIT_COMMITTER_NAME=Kaji",
			"GIT_COMMITTER_EMAIL=kaji@example.com",
		)
	}
	return env
}

func (tpl *gitTemplate) load(bare bool) ([]gitTemplateEntry, error) {
	tpl.once.Do(func() {
		tmp, err := os.MkdirTemp("", "kaji-git-tpl-")
		if err != nil {
			tpl.err = err
			return
		}
		defer os.RemoveAll(tmp)

		args := []string{"init", "--quiet", "--template=", "-b", "main"}
		if bare {
			args = append(args, "--bare")
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = tmp
		cmd.Env = fastGitEnv(true)
		if out, err := cmd.CombinedOutput(); err != nil {
			tpl.err = fmt.Errorf("git %v: %s (%v)", args, out, err)
			return
		}

		src := tmp
		if !bare {
			src = filepath.Join(tmp, ".git")
		}
		// Ensure hooks directory exists so tests writing .git/hooks/* work identically to standard git init.
		if err := os.MkdirAll(filepath.Join(src, "hooks"), 0o755); err != nil {
			tpl.err = err
			return
		}
		cfgPath := filepath.Join(src, "config")
		cfgBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			tpl.err = err
			return
		}
		if err := os.WriteFile(cfgPath, append(cfgBytes, testGitConfigSuffix...), 0o644); err != nil {
			tpl.err = err
			return
		}

		var entries []gitTemplateEntry
		err = filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(src, path)
			if err != nil || rel == "." {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if d.IsDir() {
				entries = append(entries, gitTemplateEntry{rel: rel, isDir: true, mode: info.Mode().Perm()})
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entries = append(entries, gitTemplateEntry{rel: rel, mode: info.Mode().Perm(), data: data})
			return nil
		})
		if err != nil {
			tpl.err = err
			return
		}
		tpl.entries = entries
	})
	return tpl.entries, tpl.err
}

func materializeGitTemplate(dst string, bare bool) error {
	tpl := &workRepoTemplate
	if bare {
		tpl = &bareRepoTemplate
	}
	entries, err := tpl.load(bare)
	if err != nil {
		return err
	}
	gitDir := dst
	if !bare {
		gitDir = filepath.Join(dst, ".git")
	}
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		p := filepath.Join(gitDir, e.rel)
		if e.isDir {
			if err := os.Mkdir(p, e.mode); err != nil && !os.IsExist(err) {
				if err := os.MkdirAll(p, e.mode); err != nil {
					return err
				}
			}
			continue
		}
		if err := os.WriteFile(p, e.data, e.mode); err != nil {
			return err
		}
	}
	return nil
}

func resolveGitConfigPath(dir string) (string, bool) {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err == nil {
		if info.IsDir() {
			cfg := filepath.Join(dotGit, "config")
			if _, err := os.Stat(cfg); err == nil {
				return cfg, true
			}
			return "", false
		}
		// Worktree .git file: defer to git so commondir resolution stays exact.
		return "", false
	}
	// Bare repository check (HEAD + config directly in dir).
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		cfg := filepath.Join(dir, "config")
		if _, err := os.Stat(cfg); err == nil {
			return cfg, true
		}
	}
	return "", false
}

func isSimpleGitToken(s string) bool {
	if s == "" || s[0] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func isSimpleConfigValue(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c == '"' || c == '\\' || c == '#' || c == ';' {
			return false
		}
	}
	if len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		return false
	}
	return true
}

func isSafeBranchName(branch string) bool {
	if branch == "" || branch[0] == '-' || branch[0] == '/' || branch[len(branch)-1] == '/' || strings.Contains(branch, "..") || strings.Contains(branch, "//") {
		return false
	}
	for i := 0; i < len(branch); i++ {
		c := branch[i]
		if c <= 0x20 || c >= 0x7f || c == '~' || c == '^' || c == ':' || c == '?' || c == '*' || c == '[' || c == '\\' {
			return false
		}
	}
	return true
}

// tryFastGit handles common setup commands (init, local config set, remote add) in-process
// without spawning git subprocesses, falling back to real git on uncommon flags or syntax.
func tryFastGit(dir string, args []string) (handled bool, err error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "init":
		return tryFastGitInit(dir, args)
	case "config":
		return tryFastGitConfig(dir, args)
	case "remote":
		return tryFastGitRemoteAdd(dir, args)
	}
	return false, nil
}

// tryFastGitInit handles standard `git init [-q|--quiet] [--bare] [-b <branch>] [target]` calls from an in-memory template without spawning git, falling back to real git when GIT_TEMPLATE_DIR or uncommon flags are used.
func tryFastGitInit(dir string, args []string) (handled bool, err error) {
	if len(args) == 0 || args[0] != "init" || os.Getenv("GIT_TEMPLATE_DIR") != "" {
		return false, nil
	}
	var bare bool
	var branch string
	var target string
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "-q", "--quiet":
		case "--bare":
			bare = true
		case "-b":
			if i+1 >= len(args) {
				return false, nil
			}
			i++
			branch = args[i]
		default:
			if strings.HasPrefix(args[i], "-") || target != "" {
				return false, nil
			}
			target = args[i]
		}
	}
	if branch == "" {
		branch = "main"
	}
	if !isSafeBranchName(branch) {
		return false, nil
	}
	dst := dir
	if target != "" {
		if filepath.IsAbs(target) {
			dst = target
		} else {
			dst = filepath.Join(dir, target)
		}
	}
	if err := materializeGitTemplate(dst, bare); err != nil {
		return false, err
	}
	if branch != "main" {
		headPath := filepath.Join(dst, ".git", "HEAD")
		if bare {
			headPath = filepath.Join(dst, "HEAD")
		}
		if err := os.WriteFile(headPath, []byte("ref: refs/heads/"+branch+"\n"), 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}

// tryFastGitConfig handles simple 2-argument local config writes (`git config section.key value`)
// by appending directly to .git/config instead of spawning git.
func tryFastGitConfig(dir string, args []string) (handled bool, err error) {
	if len(args) != 3 || args[0] != "config" {
		return false, nil
	}
	key, val := args[1], args[2]
	if strings.HasPrefix(key, "-") || !isSimpleConfigValue(val) {
		return false, nil
	}
	section, field, ok := strings.Cut(key, ".")
	if !ok || strings.IndexByte(field, '.') >= 0 || !isSimpleGitToken(section) || !isSimpleGitToken(field) {
		return false, nil
	}
	cfgPath, ok := resolveGitConfigPath(dir)
	if !ok {
		return false, nil
	}
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	_, werr := fmt.Fprintf(f, "\n[%s]\n\t%s = %s\n", strings.ToLower(section), field, val)
	cerr := f.Close()
	if werr != nil {
		return true, werr
	}
	if cerr != nil {
		return true, cerr
	}
	return true, nil
}

// tryFastGitRemoteAdd handles `git remote add <name> <url>` by appending the remote section
// directly to .git/config when the remote does not yet exist.
func tryFastGitRemoteAdd(dir string, args []string) (handled bool, err error) {
	if len(args) != 4 || args[0] != "remote" || args[1] != "add" {
		return false, nil
	}
	name, url := args[2], args[3]
	if !isSimpleGitToken(name) || url == "" || !isSimpleConfigValue(url) {
		return false, nil
	}
	cfgPath, ok := resolveGitConfigPath(dir)
	if !ok {
		return false, nil
	}
	existing, err := os.ReadFile(cfgPath)
	if err != nil {
		return false, nil
	}
	header := fmt.Sprintf("[remote %q]", name)
	if strings.Contains(string(existing), header) {
		// Let real git produce the exact duplicate-remote error if any test expects failure.
		return false, nil
	}
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	_, werr := fmt.Fprintf(f, "\n%s\n\turl = %s\n\tfetch = +refs/heads/*:refs/remotes/%s/*\n", header, url, name)
	cerr := f.Close()
	if werr != nil {
		return true, werr
	}
	if cerr != nil {
		return true, cerr
	}
	return true, nil
}

// InitRepoWithOrigin materializes a bare main repository at origin and a linked checkout at worktree with origin remote and user identity configured, avoiding 4 sequential git subprocesses.
func InitRepoWithOrigin(t testing.TB, origin, worktree, userName, userEmail string) {
	t.Helper()
	if err := materializeGitTemplate(origin, true); err != nil {
		t.Fatalf("init bare origin %s: %v", origin, err)
	}
	if err := materializeGitTemplate(worktree, false); err != nil {
		t.Fatalf("init worktree %s: %v", worktree, err)
	}
	cfgPath := filepath.Join(worktree, ".git", "config")
	f, err := os.OpenFile(cfgPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := fmt.Fprintf(f, "\n[remote \"origin\"]\n\turl = %s\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n[branch \"main\"]\n\tremote = origin\n\tmerge = refs/heads/main\n[user]\n\tname = %s\n\temail = %s\n", origin, userName, userEmail)
	cerr := f.Close()
	if werr != nil {
		t.Fatal(werr)
	}
	if cerr != nil {
		t.Fatal(cerr)
	}
}
