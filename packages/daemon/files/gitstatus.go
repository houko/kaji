//go:build !js

package files

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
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
	defer s.gitMu.Unlock()
	for root := range s.gitRuns {
		if within(root, abs) || within(abs, root) {
			delete(s.gitRuns, root)
		}
	}
}

// within reports whether p is dir or inside it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// readGitStates reads the change marks of the workspace at absRoot, none outside a Git work tree.
func readGitStates(absRoot string) gitStates {
	out := gitStates{paths: make(map[string]string), dirs: make(map[string]string)}
	ctx, cancel := context.WithTimeout(context.Background(), gitStatusTimeout)
	defer cancel()
	git := func(args ...string) (string, bool) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = absRoot
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		err := cmd.Run()
		return stdout.String(), err == nil
	}
	// Git names paths from the repository's root, which is above the workspace when that is a folder of the repository.
	prefix, ok := git("rev-parse", "--show-prefix")
	if !ok {
		return out
	}
	prefix = strings.TrimSuffix(prefix, "\n")
	// Every untracked file is listed by itself, so the files of a new folder are marked too. With -z git neither quotes nor escapes names.
	status, ok := git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if !ok {
		return out
	}
	records := strings.Split(status, "\x00")
	for i := 0; i < len(records); i++ {
		if len(records[i]) < 4 {
			continue
		}
		code, name := records[i][:2], records[i][3:]
		if strings.ContainsAny(code, "RC") {
			// The next record is the path it was renamed or copied from.
			i++
		}
		rel, ok := strings.CutPrefix(strings.TrimSuffix(name, "/"), prefix)
		if !ok {
			continue
		}
		state := "M"
		switch {
		case strings.Contains(code, "?"):
			state = "?"
		case strings.Contains(code, "D"):
			state = "D"
		case strings.Contains(code, "A"):
			state = "A"
		case strings.Contains(code, "R"):
			state = "R"
		}
		out.paths[rel] = state
		for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
			if have := out.dirs[dir]; have == "" {
				out.dirs[dir] = state
			} else if have != state {
				out.dirs[dir] = "M"
			}
		}
	}
	return out
}
