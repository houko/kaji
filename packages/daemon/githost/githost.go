//go:build !js

// Package githost runs git and the hosting CLIs and accesses files for a client that shows a full Git view of a workspace's repository. It serves the git_host.* requests: each names a workspace, and nothing outside that workspace's repository is reached. A holder of workspace.write can also open a terminal, and git runs a repository's hooks, so this confines a client's mistakes rather than a hostile client; see policy.go.
package githost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// scopeAge is how long a repository's directories are trusted before they are read again.
	scopeAge = 5 * time.Second
	// maxRuns is how many commands one client runs at once; more wait their turn, and maxWaiting of them may.
	maxRuns, maxWaiting = 6, 64
	// maxTempDirs bounds the temporary directories one client holds.
	maxTempDirs = 16
)

// programs are the commands a Git view runs.
var programs = []string{"git", "git-lfs", "gh", "glab"}

// homebrewDirs are searched after PATH, since a daemon started from the Finder does not get them there.
var homebrewDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

var tempPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}\*?$`)

// Service serves every client; New makes one.
type Service struct {
	// workspace returns the directory of a workspace that can be worked in.
	workspace func(id string) (string, error)

	mu      sync.Mutex
	closed  bool
	scopes  map[string]cachedScope
	clients map[string]*clientState
}

type cachedScope struct {
	*scope
	at time.Time
}

// clientState is what one connection holds.
type clientState struct {
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
	// The rest is guarded by Service.mu. cancelled holds the runs cancelled before they began, as requests are served side by side.
	runs      map[string]*run
	cancelled []string
	temps     []alias
}

// New serves the workspaces that workspace finds.
func New(workspace func(id string) (string, error)) *Service {
	return &Service{workspace: workspace, scopes: map[string]cachedScope{}, clients: map[string]*clientState{}}
}

// client returns the state of the connection id, made at its first request. ctx is the connection's.
func (s *Service) client(ctx context.Context, id string) (*clientState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return nil, errors.New("the connection is closed")
	}
	c := s.clients[id]
	if c == nil {
		c = &clientState{slots: make(chan struct{}, maxRuns), runs: map[string]*run{}}
		c.ctx, c.cancel = context.WithCancel(ctx)
		s.clients[id] = c
	}
	return c, nil
}

// ReleaseClient stops a connection's commands and removes its temporary directories. The connection's context has ended by then, so no request brings the client back.
func (s *Service) ReleaseClient(id string) {
	s.mu.Lock()
	c := s.clients[id]
	delete(s.clients, id)
	var temps []alias
	if c != nil {
		temps, c.temps = c.temps, nil
		c.cancel()
	}
	s.mu.Unlock()
	for _, temp := range temps {
		_ = os.RemoveAll(temp.real)
	}
}

// Close releases every client.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	ids := make([]string, 0, len(s.clients))
	for id := range s.clients {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.ReleaseClient(id)
	}
}

// inScope calls check with the workspace's scope, and once more with a fresh one if it refuses: a worktree may have been added since.
func (s *Service) inScope(ctx context.Context, workspaceID string, check func(*scope) error) error {
	cwd, err := s.workspace(workspaceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	cached, ok := s.scopes[workspaceID]
	s.mu.Unlock()
	if ok && time.Since(cached.at) < scopeAge && cached.asked == cwd && check(cached.scope) == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	fresh, err := openScope(ctx, cwd)
	if err != nil {
		return err
	}
	s.mu.Lock()
	for id, old := range s.scopes {
		if time.Since(old.at) > scopeAge {
			delete(s.scopes, id)
		}
	}
	s.scopes[workspaceID] = cachedScope{fresh, time.Now()}
	s.mu.Unlock()
	return check(fresh)
}

// lookPath finds one of programs as Run runs it.
func lookPath(name string) (string, error) {
	if !slices.Contains(programs, name) {
		return "", fmt.Errorf("%s is not allowed", name)
	}
	if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
		return path, nil
	}
	if runtime.GOOS != "windows" {
		for _, dir := range homebrewDirs {
			if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return path, nil
			}
		}
	}
	return "", fs.ErrNotExist
}

// program resolves what a request names: a program, or the path lookPath answered for it.
func program(requested string) (name, path string, err error) {
	name = strings.TrimSuffix(filepath.Base(requested), ".exe")
	path, err = lookPath(name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("%s is not installed on this computer", name)
	}
	if err != nil {
		return "", "", err
	}
	if requested != name && filepath.Clean(requested) != filepath.Clean(path) {
		return "", "", fmt.Errorf("%s is not allowed", requested)
	}
	return name, path, nil
}

// checkRun refuses a command outside the policy or the workspace's repository, and returns the directory it starts in.
func checkRun(sc *scope, name string, req protocol.GitHostRunRequest) (start string, err error) {
	start = sc.cwd
	if req.Dir != "" {
		if start, err = sc.dir(req.Dir); err != nil {
			return "", err
		}
	}
	// Each -C moves the directory that later relative paths start from.
	dir := start
	inside := func(target string) error {
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		real, err := sc.dir(target)
		if err == nil {
			dir = real
		}
		return err
	}
	beside := func(target string) error { return sc.newWorktree(dir, target) }
	switch name {
	case "git":
		err = checkGit(req.Args, inside, beside)
	case "git-lfs":
		err = checkGit(append([]string{"lfs"}, req.Args...), inside, beside)
	default:
		err = checkHosting(name, req.Args, inside)
	}
	return start, err
}

// Run starts a command for the connection clientID, whose context is ctx, and returns the first part of its output.
func (s *Service) Run(ctx context.Context, clientID string, req protocol.GitHostRunRequest) (protocol.GitHostRunPart, error) {
	var none protocol.GitHostRunPart
	c, err := s.client(ctx, clientID)
	if err != nil {
		return none, err
	}
	if len(req.Stdin) > protocol.MaxGitHostInputBytes {
		return none, errors.New("the command's input is too large")
	}
	name, path, err := program(req.Program)
	if err != nil {
		return none, err
	}
	if err := checkEnv(req.Env, func(script string) bool { _, ok := s.temp(c, script); return ok }); err != nil {
		return none, err
	}
	var dir string
	if err := s.inScope(ctx, req.WorkspaceID, func(sc *scope) (err error) {
		dir, err = checkRun(sc, name, req)
		return err
	}); err != nil {
		return none, err
	}

	runCtx, cancel := context.WithTimeout(c.ctx, maxRunTime)
	r := newRun(cancel)
	s.mu.Lock()
	switch {
	case req.RunID == "" || c.runs[req.RunID] != nil:
		err = errors.New("the run needs an ID of its own")
	case slices.Contains(c.cancelled, req.RunID):
		err = errors.New("the command was cancelled")
	case len(c.runs) >= maxRuns+maxWaiting:
		err = errors.New("too many Git commands are running")
	default:
		c.runs[req.RunID] = r
	}
	s.mu.Unlock()
	if err != nil {
		cancel()
		return none, err
	}

	cmd := exec.CommandContext(runCtx, path, req.Args...)
	cmd.Dir, cmd.Env = dir, append(environ(), req.Env...)
	if req.Stdin != nil {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	go func() {
		defer cancel()
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		case <-runCtx.Done():
		}
		r.start(runCtx, cmd)
	}()
	go s.reap(c, req.RunID, r)
	return s.next(ctx, c, req.RunID, r)
}

// reap ends a run whose client stopped reading without cancelling it.
func (s *Service) reap(c *clientState, id string, r *run) {
	tick := time.NewTicker(unreadTime / 4)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case now := <-tick.C:
			s.mu.Lock()
			current := c.runs[id] == r
			s.mu.Unlock()
			if !current {
				return
			}
			if r.unread(now) {
				s.forget(c, id, r)
				return
			}
		}
	}
}

func (s *Service) forget(c *clientState, id string, r *run) {
	r.cancel()
	s.mu.Lock()
	if c.runs[id] == r {
		delete(c.runs, id)
	}
	s.mu.Unlock()
}

func (s *Service) next(ctx context.Context, c *clientState, id string, r *run) (protocol.GitHostRunPart, error) {
	part, err := r.next(ctx)
	if err != nil || part.Done {
		s.forget(c, id, r)
	}
	return part, err
}

// Read returns the next part of a run's output.
func (s *Service) Read(ctx context.Context, clientID, runID string) (protocol.GitHostRunPart, error) {
	s.mu.Lock()
	var r *run
	c := s.clients[clientID]
	if c != nil {
		r = c.runs[runID]
	}
	s.mu.Unlock()
	if r == nil {
		return protocol.GitHostRunPart{}, errors.New("the command is not running")
	}
	return s.next(ctx, c, runID, r)
}

// Cancel stops a run, whose Read then answers that it was cancelled, or keeps it from starting.
func (s *Service) Cancel(ctx context.Context, clientID, runID string) error {
	c, err := s.client(ctx, clientID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := c.runs[runID]; r != nil {
		r.cancel()
		delete(c.runs, runID)
		return nil
	}
	if len(c.cancelled) >= maxRuns+maxWaiting {
		c.cancelled = c.cancelled[1:]
	}
	c.cancelled = append(c.cancelled, runID)
	return nil
}

// temp places path in one of the client's temporary directories.
func (s *Service) temp(c *clientState, path string) (place, bool) {
	path = filepath.Clean(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, temp := range c.temps {
		for _, dir := range []string{temp.named, temp.real} {
			if within(path, dir) {
				rel, err := filepath.Rel(dir, path)
				return place{root: temp.real, rel: rel}, err == nil
			}
		}
	}
	return place{}, false
}

// File serves one file request for the connection clientID, whose context is ctx.
func (s *Service) File(ctx context.Context, clientID string, req protocol.GitHostFileRequest) (protocol.GitHostFileResponse, error) {
	var resp protocol.GitHostFileResponse
	c, err := s.client(ctx, clientID)
	if err != nil {
		return resp, err
	}
	// The workspace must still be there, also for a program or a temporary directory.
	if _, err := s.workspace(req.WorkspaceID); err != nil {
		return resp, err
	}
	switch req.Op {
	case protocol.GitHostLookPath:
		resp.Path, err = lookPath(req.Path)
	case protocol.GitHostMkdirTemp:
		resp.Path, err = s.mkdirTemp(c, req.Path)
	case protocol.GitHostRemoveAll:
		err = s.removeTemp(c, req.Path)
	default:
		at, ok := s.temp(c, req.Path)
		if !ok {
			err = s.inScope(ctx, req.WorkspaceID, func(sc *scope) (err error) {
				at, err = sc.find(req.Path)
				return err
			})
		}
		if err == nil {
			resp, err = access(at, req)
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return protocol.GitHostFileResponse{NotExist: true}, nil
	}
	return resp, err
}

// access reads or changes the file at a place that was checked.
func access(at place, req protocol.GitHostFileRequest) (resp protocol.GitHostFileResponse, err error) {
	root, err := os.OpenRoot(at.root)
	if err != nil {
		return resp, err
	}
	defer root.Close()
	perm := fs.FileMode(req.Mode).Perm()
	switch req.Op {
	case protocol.GitHostRead:
		resp.Data, resp.More, resp.Size, err = readPart(root, at.rel, req.Offset)
	case protocol.GitHostStat, protocol.GitHostLstat:
		stat := root.Stat
		if req.Op == protocol.GitHostLstat {
			stat = root.Lstat
		}
		var info fs.FileInfo
		if info, err = stat(at.rel); err == nil {
			resp.Mode, resp.Size = uint32(info.Mode()), info.Size()
		}
	case protocol.GitHostReadlink:
		resp.Path, err = root.Readlink(at.rel)
	case protocol.GitHostMkdirAll:
		if at.git {
			return resp, errOwnedByGit(req.Path)
		}
		err = root.MkdirAll(at.rel, perm)
	case protocol.GitHostWrite:
		// A link's target decides whether the file is git's, which os.Root alone does not ask. A link that leads nowhere is refused, as writing through it would create its target.
		real, evalErr := realPath(at.path())
		if evalErr != nil {
			return resp, evalErr
		}
		if at.git || namesGit(real) {
			return resp, errOwnedByGit(req.Path)
		}
		if len(req.Data) > protocol.MaxGitHostInputBytes {
			return resp, errors.New("the file is too large")
		}
		if info, statErr := root.Stat(at.rel); statErr == nil && !info.Mode().IsRegular() {
			return resp, fmt.Errorf("%s is not a file", req.Path)
		}
		err = root.WriteFile(at.rel, req.Data, perm)
	default:
		err = fmt.Errorf("unknown file operation %q", req.Op)
	}
	return resp, err
}

func errOwnedByGit(path string) error {
	return fmt.Errorf("%s belongs to git, which alone writes there", path)
}

// readPart reads the part of a file at offset. Only regular files are read: a pipe or a device would never end.
func readPart(root *os.Root, name string, offset int64) (data []byte, more bool, size int64, err error) {
	info, err := root.Stat(name)
	if err != nil {
		return nil, false, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, 0, fmt.Errorf("%s is not a file", name)
	}
	if info.Size() > protocol.MaxGitHostFileBytes {
		return nil, false, 0, fmt.Errorf("%s is too large", name)
	}
	if offset < 0 || offset > protocol.MaxGitHostFileBytes {
		return nil, false, 0, errors.New("invalid offset")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, false, 0, err
	}
	defer file.Close()
	data, err = io.ReadAll(io.NewSectionReader(file, offset, protocol.GitHostPartBytes))
	return data, len(data) == protocol.GitHostPartBytes, info.Size(), err
}

func (s *Service) mkdirTemp(c *clientState, pattern string) (string, error) {
	if !tempPattern.MatchString(pattern) {
		return "", errors.New("invalid temporary directory name")
	}
	dir, err := os.MkdirTemp("", pattern)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err == nil {
		s.mu.Lock()
		switch {
		case c.ctx.Err() != nil:
			err = c.ctx.Err()
		case len(c.temps) >= maxTempDirs:
			err = errors.New("too many temporary directories")
		default:
			c.temps = append(c.temps, alias{dir, real})
		}
		s.mu.Unlock()
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// removeTemp removes a temporary directory of the client's.
func (s *Service) removeTemp(c *clientState, path string) error {
	at, ok := s.temp(c, path)
	if !ok || at.rel != "." {
		return fmt.Errorf("%s is not a temporary directory of this client", path)
	}
	if err := os.RemoveAll(at.root); err != nil {
		return err
	}
	s.mu.Lock()
	c.temps = slices.DeleteFunc(c.temps, func(temp alias) bool { return temp.real == at.root })
	s.mu.Unlock()
	return nil
}
