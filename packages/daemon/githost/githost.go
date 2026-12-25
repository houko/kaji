//go:build !js

// Package githost runs git and the hosting CLIs and accesses files for a client that shows a full Git view of a workspace's repository. It serves the git_host.* requests: each names a workspace, and nothing outside that workspace's repository is reached. A holder of workspace.write can also open a terminal, and git runs a repository's hooks, so this confines a client's mistakes rather than a hostile client; see policy.go.
package githost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// scopeAge is how long a repository's directories are trusted before they are read again.
	scopeAge = 5 * time.Second
	// maxRuns is how many commands one client runs at once; more wait their turn, and maxWaiting of them may.
	maxRuns, maxWaiting = 6, 64
	// maxTempDirs bounds the temporary directories one client holds.
	maxTempDirs = 16
	// maxAnswered is how many commands that ended are remembered after their end was answered, in case the answer was lost with the connection.
	maxAnswered = 64
	// writeGap is how long after a change the next command of the same operation may follow.
	writeGap = 3 * time.Second
)

var errClosed = errors.New("the connection is closed")

// programs are the commands a Git view runs.
var programs = []string{"git", "git-lfs", "gh", "glab"}

// homebrewDirs are searched after PATH, since a daemon started from the Finder does not get them there.
var homebrewDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

// isValidTempPattern matches ^[A-Za-z0-9_-]{1,64}\*?$ without regex overhead.
func isValidTempPattern(s string) bool {
	if len(s) == 0 {
		return false
	}
	if s[len(s)-1] == '*' {
		s = s[:len(s)-1]
	}
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Options connect a Service to the daemon.
type Options struct {
	// Workspace returns the directory of a workspace that can be worked in.
	Workspace func(id string) (string, error)
	// Refuse, unless nil, says why no change of a repository may begin now, such as before a restart. One that is under way goes on.
	Refuse func() error
	// Changed, unless nil, is called after ActiveWork changed.
	Changed func()
}

// Service serves every client; New makes one.
type Service struct {
	Options
	// ctx ends the runs, which outlive the connections that started them, as the daemon closes.
	ctx     context.Context
	cancel  context.CancelFunc
	running sync.WaitGroup

	mu          sync.Mutex
	closed      bool
	scopeMu     sync.RWMutex
	scopes      map[string]cachedScope
	scopeFlight map[string]*scopeCall
	clients     map[string]*clientState
	// runs are the commands by the ID their client chose. One that ended stays for a client that has yet to hear so: answered holds those that were told, the oldest first, of which maxAnswered are kept.
	runs        map[string]*run
	answered    []*run
	answeredSet map[*run]struct{}
	// cancelled are the runs cancelled last, of which some may have yet to begin, as requests are served side by side.
	cancelled    []string
	cancelledSet map[string]struct{}
	// changing are the runs that change a repository, until writeGap after their end.
	changing map[*run]struct{}
}

type scopeCall struct {
	done chan struct{}
	cwd  string
	sc   *scope
	err  error
}

type cachedScope struct {
	*scope
	at time.Time
}

// clientState is what one connection holds. Its fields but slots are guarded by Service.mu.
type clientState struct {
	slots chan struct{}
	// released is set once the connection has ended. Its commands go on, active of them, and its temporary directories go with the last.
	released bool
	active   int
	temps    []alias
}

// New makes a Service.
func New(options Options) *Service {
	s := &Service{
		Options:      options,
		scopes:       map[string]cachedScope{},
		scopeFlight:  map[string]*scopeCall{},
		clients:      map[string]*clientState{},
		runs:         map[string]*run{},
		answeredSet:  map[*run]struct{}{},
		cancelledSet: map[string]struct{}{},
		changing:     map[*run]struct{}{},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// client returns the state of the connection id, made at its first request. ctx is the connection's.
func (s *Service) client(ctx context.Context, id string) (*clientState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return nil, errClosed
	}
	c := s.clients[id]
	if c == nil {
		c = &clientState{slots: make(chan struct{}, maxRuns)}
		s.clients[id] = c
	}
	return c, nil
}

// ReleaseClient lets go of a connection that ended. Its commands run on, as stopping one could leave the user's changes in a stash or a rebase half done, and what they need of its temporary directories stays until then. The connection's context has ended by now, so no request brings the client back.
func (s *Service) ReleaseClient(id string) {
	s.mu.Lock()
	c := s.clients[id]
	delete(s.clients, id)
	var temps []alias
	if c != nil {
		c.released = true
		temps = c.leftTemps()
	}
	s.mu.Unlock()
	removeAll(temps)
}

// leftTemps takes the temporary directories that nobody needs any more; the caller holds Service.mu.
func (c *clientState) leftTemps() []alias {
	if !c.released || c.active > 0 {
		return nil
	}
	temps := c.temps
	c.temps = nil
	return temps
}

func removeAll(temps []alias) {
	for _, temp := range temps {
		_ = os.RemoveAll(temp.real)
	}
}

// Close stops the commands, waits a moment for them to clean up after themselves, and releases every client.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	ids := slices.Collect(maps.Keys(s.clients))
	for _, r := range s.runs {
		if r.expiry != nil {
			r.expiry.Stop()
		}
	}
	s.mu.Unlock()
	s.cancel()
	stopped := make(chan struct{})
	go func() {
		s.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2*killDelay + time.Second):
	}
	for _, id := range ids {
		s.ReleaseClient(id)
	}
}

// ActiveWork lists the commands that change a repository, which a restart of the daemon would cut short. It counts them for a moment longer than they run, as an operation of a Git view is often several.
func (s *Service) ActiveWork() []protocol.DaemonBusyWork {
	s.mu.Lock()
	defer s.mu.Unlock()
	work := make([]protocol.DaemonBusyWork, 0, len(s.changing))
	for r := range s.changing {
		work = append(work, protocol.DaemonBusyWork{Kind: protocol.BusyWorkGit, ID: r.id, Title: r.change})
	}
	return work
}

func (s *Service) changed() {
	if s.Changed != nil {
		s.Changed()
	}
}

// inScope calls check with the workspace's scope, and once more with a fresh one if it refuses: a worktree may have been added since.
func (s *Service) inScope(ctx context.Context, workspaceID string, check func(*scope) error) error {
	cwd, err := s.Workspace(workspaceID)
	if err != nil {
		return err
	}
	s.scopeMu.RLock()
	cached, ok := s.scopes[workspaceID]
	s.scopeMu.RUnlock()
	if ok && time.Since(cached.at) < scopeAge && cached.asked == cwd && check(cached.scope) == nil {
		return nil
	}
	fresh, err := s.refreshScope(ctx, workspaceID, cwd)
	if err != nil {
		return err
	}
	return check(fresh)
}

// refreshScope coalesces concurrent openScope calls for the same workspace so bursts of parallel git requests spawn only one set of git discovery subprocesses.
func (s *Service) refreshScope(ctx context.Context, workspaceID, cwd string) (*scope, error) {
	s.scopeMu.Lock()
	if call := s.scopeFlight[workspaceID]; call != nil && call.cwd == cwd {
		s.scopeMu.Unlock()
		select {
		case <-call.done:
			return call.sc, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &scopeCall{done: make(chan struct{}), cwd: cwd}
	s.scopeFlight[workspaceID] = call
	s.scopeMu.Unlock()

	fresh, err := openScope(s.ctx, cwd)

	call.sc, call.err = fresh, err
	s.scopeMu.Lock()
	if s.scopeFlight[workspaceID] == call {
		delete(s.scopeFlight, workspaceID)
	}
	if err == nil {
		now := time.Now()
		for id, old := range s.scopes {
			if now.Sub(old.at) > scopeAge {
				delete(s.scopes, id)
			}
		}
		s.scopes[workspaceID] = cachedScope{fresh, now}
	}
	close(call.done)
	s.scopeMu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return fresh, err
}

type lookPathSnap struct {
	pathEnv string
	found   [4]string // indexed by programIndex(name)
}

var (
	lookPathAtom atomic.Pointer[lookPathSnap]
	lookPathMu   sync.Mutex
)

func programIndex(name string) int {
	switch name {
	case "git":
		return 0
	case "git-lfs":
		return 1
	case "gh":
		return 2
	case "glab":
		return 3
	default:
		return -1
	}
}

// lookPath finds one of programs as Run runs it.
func lookPath(name string) (string, error) {
	idx := programIndex(name)
	if idx < 0 {
		return "", fmt.Errorf("%s is not allowed", name)
	}
	pathEnv := os.Getenv("PATH")
	if snap := lookPathAtom.Load(); snap != nil && snap.pathEnv == pathEnv {
		if p := snap.found[idx]; p != "" {
			return p, nil
		}
	}

	var resolved string
	if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
		resolved = p
	} else if runtime.GOOS != "windows" {
		for _, dir := range homebrewDirs {
			if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				resolved = p
				break
			}
		}
	}
	if resolved == "" {
		return "", fs.ErrNotExist
	}
	lookPathMu.Lock()
	cur := lookPathAtom.Load()
	next := &lookPathSnap{pathEnv: pathEnv}
	if cur != nil && cur.pathEnv == pathEnv {
		next.found = cur.found
	}
	next.found[idx] = resolved
	lookPathAtom.Store(next)
	lookPathMu.Unlock()
	return resolved, nil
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

// checkRun refuses a command outside the policy or the workspace's repository. It returns the directory the command starts in and what it changes in the repository, such as "git rebase", or "" if it only reads.
func checkRun(sc *scope, name string, req protocol.GitHostRunRequest) (start, change string, err error) {
	start = sc.cwd
	if req.Dir != "" {
		if start, err = sc.dir(req.Dir); err != nil {
			return "", "", err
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
		change, err = checkGit(req.Args, inside, beside)
	case "git-lfs":
		change, err = checkGit(append([]string{"lfs"}, req.Args...), inside, beside)
	default:
		change, err = checkHosting(name, req.Args, inside)
	}
	return start, change, err
}

// Run starts a command for the connection clientID, whose context is ctx, and returns the first part of its output. A client that lost its connection before that answer asks again, and gets it without a second start.
func (s *Service) Run(ctx context.Context, clientID string, req protocol.GitHostRunRequest) (protocol.GitHostRunPart, error) {
	var none protocol.GitHostRunPart
	c, err := s.client(ctx, clientID)
	if err != nil {
		return none, err
	}
	if req.RunID == "" {
		return none, errors.New("the run needs an ID of its own")
	}
	s.mu.Lock()
	begun := s.runs[req.RunID]
	s.mu.Unlock()
	if begun != nil {
		return s.next(ctx, begun, 0)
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
	var dir, change string
	if err := s.inScope(ctx, req.WorkspaceID, func(sc *scope) (err error) {
		dir, change, err = checkRun(sc, name, req)
		return err
	}); err != nil {
		return none, err
	}
	env := append(environ(), req.Env...)
	if reachesRemote(change) {
		env = append(env, remoteEnv(ctx, runtime.GOOS, dir)...)
	}

	runCtx, cancel := context.WithTimeout(s.ctx, maxRunTime)
	r := newRun(req.RunID, change, cancel)
	if begun, err := s.begin(c, r); err != nil || begun != r {
		cancel()
		if err != nil {
			return none, err
		}
		return s.next(ctx, begun, 0)
	}
	if change != "" {
		s.changed()
	}
	cmd := exec.CommandContext(runCtx, path, req.Args...)
	cmd.Dir, cmd.Env = dir, env
	if req.Stdin != nil {
		cmd.Stdin = bytes.NewReader(req.Stdin)
	}
	go func() {
		defer s.running.Done()
		defer cancel()
		select {
		case c.slots <- struct{}{}:
			defer func() { <-c.slots }()
		case <-runCtx.Done():
		}
		r.start(runCtx, cmd)
		s.ended(c, r)
	}()
	return s.next(ctx, r, 0)
}

// begin takes r in as a command of c. It returns the run to answer from, which is another one if the same request came twice at once.
func (s *Service) begin(c *clientState, r *run) (*run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, isCancelled := s.cancelledSet[r.id]
	switch {
	case s.closed || c.released:
		return nil, errClosed
	case s.runs[r.id] != nil:
		return s.runs[r.id], nil
	case isCancelled:
		return nil, errors.New("the command was cancelled")
	case c.active >= maxRuns+maxWaiting:
		return nil, errors.New("too many Git commands are running")
	}
	if r.change != "" {
		if len(s.changing) == 0 && s.Refuse != nil {
			if err := s.Refuse(); err != nil {
				return nil, err
			}
		}
		s.changing[r] = struct{}{}
	}
	s.runs[r.id] = r
	c.active++
	s.running.Add(1)
	return r, nil
}

// ended lets go of what r held of its client and keeps its answer for a while.
func (s *Service) ended(c *clientState, r *run) {
	keep := keepRead
	if r.change != "" {
		keep = keepChange
	}
	s.mu.Lock()
	c.active--
	temps := c.leftTemps()
	if !s.closed {
		r.expiry = time.AfterFunc(keep, func() { s.forget(r) })
	}
	s.mu.Unlock()
	removeAll(temps)
	if r.change == "" {
		return
	}
	time.AfterFunc(writeGap, func() {
		s.mu.Lock()
		delete(s.changing, r)
		closed := s.closed
		s.mu.Unlock()
		if !closed {
			s.changed()
		}
	})
}

func (s *Service) forget(r *run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runs[r.id] == r {
		delete(s.runs, r.id)
	}
}

func (s *Service) next(ctx context.Context, r *run, number int) (protocol.GitHostRunPart, error) {
	part, err := r.next(ctx, number)
	if err == nil && part.Done {
		s.mu.Lock()
		if _, seen := s.answeredSet[r]; !seen {
			s.answeredSet[r] = struct{}{}
			s.answered = append(s.answered, r)
			if len(s.answered) > maxAnswered {
				evicted := s.answered[0]
				delete(s.runs, evicted.id)
				delete(s.answeredSet, evicted)
				copy(s.answered, s.answered[1:])
				s.answered[len(s.answered)-1] = nil
				s.answered = s.answered[:len(s.answered)-1]
			}
		}
		s.mu.Unlock()
	}
	return part, err
}

// Read returns the part of a run's output with that number, on whichever connection asks for it.
func (s *Service) Read(ctx context.Context, runID string, number int) (protocol.GitHostRunPart, error) {
	s.mu.Lock()
	r := s.runs[runID]
	s.mu.Unlock()
	if r == nil {
		return protocol.GitHostRunPart{}, errNotRunning
	}
	return s.next(ctx, r, number)
}

// Cancel stops a run, whose Read then answers that it was cancelled, or keeps it from starting.
func (s *Service) Cancel(runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[runID]; r != nil {
		r.cancel()
		delete(s.runs, runID)
	}
	if _, already := s.cancelledSet[runID]; !already {
		if len(s.cancelled) >= 4*(maxRuns+maxWaiting) {
			delete(s.cancelledSet, s.cancelled[0])
			copy(s.cancelled, s.cancelled[1:])
			s.cancelled[len(s.cancelled)-1] = runID
		} else {
			s.cancelled = append(s.cancelled, runID)
		}
		s.cancelledSet[runID] = struct{}{}
	}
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
	if _, err := s.Workspace(req.WorkspaceID); err != nil {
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
		return readPart(root, at.rel, req)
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
		if real, err = filepath.Rel(at.root, real); err == nil {
			err = replaceFile(root, real, req.Data, perm)
		}
	default:
		err = fmt.Errorf("unknown file operation %q", req.Op)
	}
	return resp, err
}

func errOwnedByGit(path string) error {
	return fmt.Errorf("%s belongs to git, which alone writes there", path)
}

// replaceFile gives the file name the content data, or makes it with perm. The file has either its old content or all of the new at any moment, also when the disk is full or the daemon ends in between, as what it held may be nowhere else.
func replaceFile(root *os.Root, name string, data []byte, perm fs.FileMode) error {
	old, err := root.Stat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if old != nil {
		// A file that may not be written is not replaced either.
		file, err := root.OpenFile(name, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_ = file.Close()
	}
	temp := filepath.Join(filepath.Dir(name), ".kaji-"+uuid.NewString()[:8])
	file, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if errors.Is(err, fs.ErrPermission) {
		// The folder may be closed to new files while the file itself is not.
		return root.WriteFile(name, data, perm)
	}
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil && old != nil {
		err = file.Chmod(old.Mode())
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		if root.Rename(temp, name) == nil {
			return nil
		}
		// Windows does not replace a file that another program has open, though it may let it be written. The disk has room, as the copy went through.
		err = root.WriteFile(name, data, perm)
	}
	_ = root.Remove(temp)
	return err
}

var readPartSlicePool = sync.Pool{
	New: func() any {
		b := make([]byte, protocol.GitHostPartBytes+1)
		return &b
	},
}

func readPartAt(file *os.File, offset int64, dst []byte) (int, error) {
	total := 0
	for total < len(dst) {
		n, err := file.ReadAt(dst[total:], offset+int64(total))
		total += n
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// readPart reads the part of a file at the request's offset. Only regular files are read: a pipe or a device would never end.
func readPart(root *os.Root, name string, req protocol.GitHostFileRequest) (resp protocol.GitHostFileResponse, err error) {
	info, err := root.Stat(name)
	if err != nil {
		return resp, err
	}
	if !info.Mode().IsRegular() {
		return resp, fmt.Errorf("%s is not a file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return resp, err
	}
	defer file.Close()
	resp.Size = info.Size()
	if resp.Size > protocol.MaxGitHostBinaryBytes {
		// git looks for a zero byte in as much of a file to call it binary.
		var sniff [8000]byte
		n, _ := file.ReadAt(sniff[:], 0)
		start := sniff[:n]
		limit := int64(protocol.MaxGitHostInputBytes)
		if strings.HasPrefix(http.DetectContentType(start), "image/") {
			limit = protocol.MaxGitHostFileBytes
		} else if bytes.IndexByte(start, 0) >= 0 {
			limit = protocol.MaxGitHostBinaryBytes
		}
		if resp.Size > limit {
			return protocol.GitHostFileResponse{}, fmt.Errorf("%s is too large", name)
		}
	}
	if req.Offset < 0 || req.Offset > protocol.MaxGitHostFileBytes {
		return protocol.GitHostFileResponse{}, errors.New("invalid offset")
	}
	bp := readPartSlicePool.Get().(*[]byte)
	defer readPartSlicePool.Put(bp)
	buf := *bp
	if req.Offset == 0 && len(req.Known) > 0 {
		if resp.Size <= protocol.GitHostPartBytes {
			// Single-pass read using a pooled fixed-size slice for files that fit in one part.
			n, readErr := readPartAt(file, 0, buf[:protocol.GitHostPartBytes+1])
			if readErr != nil {
				return protocol.GitHostFileResponse{}, readErr
			}
			if n <= protocol.GitHostPartBytes {
				raw := buf[:n]
				sum := sha256.Sum256(raw)
				if bytes.Equal(sum[:], req.Known) {
					resp.Same = true
					return resp, nil
				}
				resp.More = n == protocol.GitHostPartBytes
				packed, isPacked := protocol.PackGitHostOutput(raw)
				if isPacked {
					resp.Data, resp.Packed = packed, true
				} else {
					resp.Data = bytes.Clone(raw)
				}
				return resp, nil
			}
		}
		sum := sha256.New()
		if _, err := io.CopyBuffer(sum, io.NewSectionReader(file, 0, protocol.MaxGitHostFileBytes+1), buf[:32<<10]); err != nil {
			return protocol.GitHostFileResponse{}, err
		}
		if bytes.Equal(sum.Sum(nil), req.Known) {
			resp.Same = true
			return resp, nil
		}
	}
	n, err := readPartAt(file, req.Offset, buf[:protocol.GitHostPartBytes])
	raw := buf[:n]
	resp.More = n == protocol.GitHostPartBytes
	packed, isPacked := protocol.PackGitHostOutput(raw)
	if isPacked {
		resp.Data, resp.Packed = packed, true
	} else {
		resp.Data = bytes.Clone(raw)
	}
	return resp, err
}

func (s *Service) mkdirTemp(c *clientState, pattern string) (string, error) {
	if !isValidTempPattern(pattern) {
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
		case c.released:
			err = errClosed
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
