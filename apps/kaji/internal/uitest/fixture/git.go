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

// fastGitConfigArgs disables background gc/maintenance, fsync, and GPG signing for isolated test repositories.
var fastGitConfigArgs = []string{
	"-c", "gc.auto=0",
	"-c", "gc.autoDetach=false",
	"-c", "maintenance.autoDetach=false",
	"-c", "core.fsync=none",
	"-c", "commit.gpgsign=false",
	"-c", "tag.gpgsign=false",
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
			if err := os.MkdirAll(p, e.mode); err != nil {
				return err
			}
			continue
		}
		if err := os.WriteFile(p, e.data, e.mode); err != nil {
			return err
		}
	}
	return nil
}

// tryFastGitInit handles standard `git init [-q|--quiet] [--bare] -b main [target]` calls from an in-memory template without spawning git, falling back to real git when GIT_TEMPLATE_DIR or uncommon flags are used.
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
	if branch != "main" {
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
