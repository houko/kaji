//go:build !js

package files

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// gitStatusMaxAge bounds how long a status is reused when nothing says the checkout changed: a folder no watcher follows, or an event the platform dropped.
	gitStatusMaxAge  = 2 * time.Second
	gitStatusTimeout = 10 * time.Second
)

// gitStates holds the change marks of one workspace ("M", "A", "D", "R" or "?"), keyed by slash-separated path relative to the workspace root.
type gitStates struct {
	paths map[string]string
	// dirs marks every folder with a change somewhere below it: the mark its changes share, "M" when they differ.
	dirs map[string]string
}

func (g gitStates) of(rel string, isDir bool) string {
	if state := g.paths[rel]; state != "" || !isDir {
		return state
	}
	return g.dirs[rel]
}

// gitStatusRun is one read of a workspace's status, shared by every listing that asks while it runs and for gitStatusMaxAge after.
type gitStatusRun struct {
	done   chan struct{}
	states gitStates
	readAt time.Time // zero while the read runs, guarded by Service.gitMu
}

// gitStates returns the change marks of the workspace at absRoot. The tree lists each expanded folder by itself, so listings made together share one git status.
func (s *Service) gitStates(absRoot string) gitStates {
	s.gitMu.RLock()
	if run := s.gitRuns[absRoot]; run != nil && (run.readAt.IsZero() || time.Since(run.readAt) < gitStatusMaxAge) {
		s.gitMu.RUnlock()
		<-run.done
		return run.states
	}
	s.gitMu.RUnlock()

	s.gitMu.Lock()
	if run := s.gitRuns[absRoot]; run != nil && (run.readAt.IsZero() || time.Since(run.readAt) < gitStatusMaxAge) {
		s.gitMu.Unlock()
		<-run.done
		return run.states
	}
	run := &gitStatusRun{done: make(chan struct{})}
	if s.gitRuns == nil {
		s.gitRuns = make(map[string]*gitStatusRun)
	}
	s.gitRuns[absRoot] = run
	s.gitMu.Unlock()

	run.states = readGitStates(absRoot)
	s.gitMu.Lock()
	run.readAt = time.Now()
	s.gitMu.Unlock()
	close(run.done)
	return run.states
}

// InvalidateGitStatus makes the next listing read Git again for every workspace that contains dir or lies inside it, since a change in a checkout shows in both. A read under way still answers the listings that wait for it, but no later one.
func (s *Service) InvalidateGitStatus(dir string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	s.gitMu.Lock()
	for root := range s.gitRuns {
		if within(root, abs) || within(abs, root) {
			delete(s.gitRuns, root)
		}
	}
	s.gitMu.Unlock()
	s.walkCache.invalidate(abs)
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// readGitStates reads the change marks of the workspace at absRoot, none outside a Git work tree.
func readGitStates(absRoot string) gitStates {
	var out gitStates
	hasEnvOverride := os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" || os.Getenv("GIT_CEILING_DIRECTORIES") != ""
	atRepoRoot := false
	if !hasEnvOverride {
		if _, err := os.Lstat(filepath.Join(absRoot, ".git")); err == nil {
			atRepoRoot = true
		} else if !hasAncestorDotGit(absRoot) {
			return out
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitStatusTimeout)
	defer cancel()
	git := func(args ...string) ([]byte, bool) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = absRoot
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		var stdout bytes.Buffer
		stdout.Grow(4096)
		cmd.Stdout = &stdout
		err := cmd.Run()
		return stdout.Bytes(), err == nil
	}

	var (
		prefixBytes []byte
		prefixOK    = true
		status      []byte
		statusOK    bool
	)
	if atRepoRoot {
		// .git sits directly at absRoot, so the repository prefix is "".
		status, statusOK = git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	} else {
		// Git names paths from the repository's root, which is above the workspace when that is a folder of the repository.
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			prefixBytes, prefixOK = git("rev-parse", "--show-prefix")
		}()
		go func() {
			defer wg.Done()
			status, statusOK = git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
		}()
		wg.Wait()
	}
	if !prefixOK || !statusOK || len(status) == 0 {
		return out
	}
	if nRec := bytes.Count(status, []byte{0}); nRec > 0 {
		out.paths = make(map[string]string, nRec)
	} else {
		out.paths = make(map[string]string)
	}
	prefix := bytes.TrimSuffix(prefixBytes, []byte{'\n'})
	for len(status) > 0 {
		var rec []byte
		if z := bytes.IndexByte(status, 0); z >= 0 {
			rec, status = status[:z], status[z+1:]
		} else {
			rec, status = status, nil
		}
		if len(rec) < 4 {
			continue
		}
		c0, c1 := rec[0], rec[1]
		name := rec[3:]
		if c0 == 'R' || c1 == 'R' || c0 == 'C' || c1 == 'C' {
			// The next record is the path it was renamed or copied from.
			if z := bytes.IndexByte(status, 0); z >= 0 {
				status = status[z+1:]
			} else {
				status = nil
			}
		}
		if len(name) > 0 && name[len(name)-1] == '/' {
			name = name[:len(name)-1]
		}
		relBytes, ok := bytes.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		state := "M"
		switch {
		case c0 == '?' || c1 == '?':
			state = "?"
		case c0 == 'D' || c1 == 'D':
			state = "D"
		case c0 == 'A' || c1 == 'A':
			state = "A"
		case c0 == 'R' || c1 == 'R':
			state = "R"
		}
		rel := string(relBytes)
		out.paths[rel] = state
		if slash := strings.LastIndexByte(rel, '/'); slash > 0 {
			if out.dirs == nil {
				out.dirs = make(map[string]string, 16)
			}
			for dir := rel[:slash]; ; {
				if have := out.dirs[dir]; have == "" {
					out.dirs[dir] = state
				} else if have != state {
					out.dirs[dir] = "M"
				}
				next := strings.LastIndexByte(dir, '/')
				if next <= 0 {
					break
				}
				dir = dir[:next]
			}
		}
	}
	return out
}
