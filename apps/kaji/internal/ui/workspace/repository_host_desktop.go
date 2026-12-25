//go:build !js && !ios && !android

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var _ host.Host = (*daemonHost)(nil)

const (
	// reconnectWait is how long a command waits for the connection to come back, and reconnectPoll how often it looks.
	reconnectWait = 10 * time.Minute
	reconnectPoll = 100 * time.Millisecond
	// maxKnownBytes bounds the file contents kept so that a reload does not transfer them again.
	maxKnownBytes = 64 << 20
)

// daemonHost is the machine a workspace's daemon runs on, this one or another: the repository view reaches it only through the daemon, which confines it to the workspace's repository.
type daemonHost struct {
	app         *state.AppState
	workspaceID string
	// hostID is the computer the daemon runs on. The app may turn to another one while a write of the view is under way.
	hostID string
	os     string
	// language is the app's, for the host's own errors. The view calls the host from goroutines of its own, which must not read the app's signals.
	language atomic.Pointer[string]
	// hold waits until a change of the checkout at dir, or of the workspace's own when dir is empty, may be made, and returns why it may not. waited is set when the user was asked first.
	hold func(ctx context.Context, dir string) (waited bool, err error)
	mu   sync.Mutex
	// temps are the temporary directories made for the view, whose files are nobody else's.
	temps []string
	// write is the write of the view that is under way.
	write repositoryWrite
	// known are the file contents read last, by path, together at most maxKnownBytes.
	known      map[string]knownFile
	knownBytes int
	// lookPaths caches resolved program paths on this daemon host.
	lookPaths map[string]string
}

type knownFile struct {
	data []byte
	sum  [32]byte
}

// repositoryWrite is one operation of the view, which may take several commands.
type repositoryWrite struct {
	running bool
	// stashed is set while a stash made by it may hold the user's changes, and lost once it gave up waiting for the connection.
	stashed, lost bool
}

func newDaemonHost(app *state.AppState, workspaceID string, hold func(context.Context, string) (bool, error)) *daemonHost {
	h := &daemonHost{app: app, workspaceID: workspaceID, hostID: app.ActiveHostID.GetUntracked(), os: app.ServerInfo.GetUntracked().OS, hold: hold}
	h.setLanguage(app.LanguagePref.GetUntracked())
	if h.os == "" {
		h.os = runtime.GOOS
	}
	return h
}

func (h *daemonHost) setLanguage(language string) { h.language.Store(&language) }

func (h *daemonHost) messages() locales.Messages { return locales.In(*h.language.Load()) }

func (h *daemonHost) OS() string { return h.os }

// connect finds the connection to the daemon. One that was lost, or is missing in the middle of a write, is waited for: a checkout that stops between its commands would leave the user's changes in a stash.
func (h *daemonHost) connect(ctx context.Context, lost *client.Client) (*client.Client, error) {
	usable := func() *client.Client {
		if cl := h.app.HostClient(h.hostID); cl != nil && cl != lost && cl.Connected() {
			return cl
		}
		return nil
	}
	if cl := usable(); cl != nil {
		return cl, nil
	}
	h.mu.Lock()
	wait := (lost != nil || h.write.running) && !h.write.lost
	h.mu.Unlock()
	if !wait {
		return nil, errors.New(h.messages().DaemonNotConnected())
	}
	ctx, cancel := context.WithTimeout(ctx, reconnectWait)
	defer cancel()
	tick := time.NewTicker(reconnectPoll)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if cl := usable(); cl != nil {
				return cl, nil
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				h.mu.Lock()
				h.write.lost = h.write.running
				h.mu.Unlock()
			}
			return nil, errors.New(h.messages().DaemonNotConnected())
		}
	}
}

// endWrite is called when a write of the view is over.
func (h *daemonHost) endWrite() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.write = repositoryWrite{}
}

// allowance is the time the view gives one of its calls. Its clock stands still while the user is asked something and while the connection is away, which would otherwise leave the command itself too little and have it stopped halfway.
type allowance struct {
	context.Context
	end context.CancelCauseFunc

	mu     sync.Mutex
	paused int
	left   time.Duration
	since  time.Time
	// timer runs while the clock does, and is nil for a call without a limit.
	timer *time.Timer
}

// newAllowance takes the deadline of ctx for the time given. ctx still ends the allowance when it is cancelled, though no longer once its own deadline has passed, as nothing tells the two apart from then on.
func newAllowance(ctx context.Context) (a *allowance, done func()) {
	if a, ok := ctx.(*allowance); ok {
		return a, func() {}
	}
	a = &allowance{since: time.Now()}
	a.Context, a.end = context.WithCancelCause(context.WithoutCancel(ctx))
	cancelled := func() {
		if errors.Is(ctx.Err(), context.Canceled) {
			a.end(context.Canceled)
		}
	}
	// At once if it has happened already: no command may start any more then.
	cancelled()
	stop := context.AfterFunc(ctx, cancelled)
	if deadline, ok := ctx.Deadline(); ok {
		a.left = time.Until(deadline)
		a.timer = time.AfterFunc(a.left, func() { a.end(context.DeadlineExceeded) })
	}
	return a, func() {
		stop()
		a.pause()
		a.end(context.Canceled)
	}
}

// pause stops the clock until as many calls of resume.
func (a *allowance) pause() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.paused++; a.paused == 1 && a.timer != nil {
		a.timer.Stop()
		a.left -= time.Since(a.since)
	}
}

func (a *allowance) resume() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.paused--; a.paused == 0 && a.timer != nil && a.Err() == nil {
		a.since = time.Now()
		a.timer.Reset(max(a.left, 0))
	}
}

// failure is err, or why the allowance ended if that is what caused it.
func (a *allowance) failure(err error) error {
	if err != nil && a.Err() != nil {
		return context.Cause(a)
	}
	return err
}

// ask holds a change of the checkout at dir back until the user agrees.
func (h *daemonHost) ask(a *allowance, dir string) (waited bool, err error) {
	a.pause()
	defer a.resume()
	if waited, err = h.hold(a, dir); err != nil {
		return waited, a.failure(err)
	}
	h.mu.Lock()
	h.write.running = true
	h.mu.Unlock()
	return waited, nil
}

// reach is connect with the clock of a standing still.
func (h *daemonHost) reach(a *allowance) client.GitHostConnect {
	return func(ctx context.Context, lost *client.Client) (*client.Client, error) {
		a.pause()
		defer a.resume()
		return h.connect(ctx, lost)
	}
}

func (h *daemonHost) Run(ctx context.Context, cmd host.Command) (int, error) {
	a, done := newAllowance(ctx)
	defer done()
	if dir, changes := changesCheckout(cmd); changes {
		if _, err := h.ask(a, dir); err != nil {
			return -1, err
		}
	}
	code, err := client.GitHostRunOver(a, h.reach(a), protocol.GitHostRunRequest{WorkspaceID: h.workspaceID, Program: cmd.Name, Args: cmd.Args, Dir: cmd.Dir, Env: cmd.Env, Stdin: cmd.Stdin}, cmd.Stdout, cmd.Stderr)
	return code, a.failure(h.afterRun(cmd, code, err))
}

// afterRun keeps track of where the user's changes are during a write, and says so if the connection stayed away while they were in a stash.
func (h *daemonHost) afterRun(cmd host.Command, code int, err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.write.running {
		return err
	}
	if i, succeeded := slices.Index(cmd.Args, "stash"), err == nil && code == 0; i >= 0 && i+1 < len(cmd.Args) {
		switch cmd.Args[i+1] {
		case "push":
			// Without an answer the stash may have been made.
			h.write.stashed = succeeded || err != nil
		case "pop":
			h.write.stashed = !succeeded
		}
	}
	if err != nil && h.write.lost && h.write.stashed {
		return errors.New(h.messages().RepositoryStashLeft())
	}
	return err
}

// file makes a file request. One whose answer was lost with the connection is made again, but for a write: the file may have changed since.
func (h *daemonHost) file(ctx context.Context, req protocol.GitHostFileRequest) (resp protocol.GitHostFileResponse, err error) {
	req.WorkspaceID = h.workspaceID
	err = h.onConnection(ctx, req.Op != protocol.GitHostWrite, func(ctx context.Context, cl *client.Client) error {
		resp, err = cl.GitHostFile(ctx, req)
		return err
	})
	return resp, err
}

// onConnection calls do with the connection, and with the next one if that was lost and again is set.
func (h *daemonHost) onConnection(ctx context.Context, again bool, do func(context.Context, *client.Client) error) error {
	a, done := newAllowance(ctx)
	defer done()
	reach := h.reach(a)
	var lost *client.Client
	for {
		cl, err := reach(a, lost)
		if err == nil {
			err = do(a, cl)
		}
		if cl == nil || !again || !errors.Is(err, client.ErrConnectionLost) {
			return a.failure(err)
		}
		lost = cl
	}
}

func (h *daemonHost) LookPath(ctx context.Context, name string) (string, error) {
	h.mu.Lock()
	if cached, ok := h.lookPaths[name]; ok {
		h.mu.Unlock()
		return cached, nil
	}
	h.mu.Unlock()
	resp, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostLookPath, Path: name})
	if err == nil && resp.Path != "" {
		h.mu.Lock()
		if h.lookPaths == nil {
			h.lookPaths = map[string]string{}
		}
		h.lookPaths[name] = resp.Path
		h.mu.Unlock()
	}
	return resp.Path, err
}

func (h *daemonHost) ReadFile(ctx context.Context, path string) (data []byte, err error) {
	h.mu.Lock()
	entry, hasKnown := h.known[path]
	h.mu.Unlock()
	var knownSum []byte
	if hasKnown && len(entry.data) > 0 {
		knownSum = entry.sum[:]
	}
	err = h.onConnection(ctx, true, func(ctx context.Context, cl *client.Client) error {
		data, err = cl.GitHostReadFileHashed(ctx, h.workspaceID, path, entry.data, knownSum)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !hasKnown || len(data) != len(entry.data) || (len(data) > 0 && &data[0] != &entry.data[0]) {
		h.remember(path, data)
	}
	return slices.Clone(data), nil
}

// remember keeps the content of a file for the next time it is read: the view reads every untracked file again on each reload, to count its lines.
func (h *daemonHost) remember(path string, data []byte) {
	var sum [32]byte
	if len(data) > 0 {
		sum = sha256.Sum256(data)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.knownBytes += len(data) - len(h.known[path].data)
	if h.known == nil {
		h.known = map[string]knownFile{}
	}
	h.known[path] = knownFile{data: data, sum: sum}
	for other, content := range h.known {
		if h.knownBytes <= maxKnownBytes {
			break
		}
		if other != path {
			delete(h.known, other)
			h.knownBytes -= len(content.data)
		}
	}
}

func (h *daemonHost) WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	if len(data) > protocol.MaxGitHostInputBytes {
		return errors.New("the file is too large")
	}
	a, done := newAllowance(ctx)
	defer done()
	if !h.isTemp(path) {
		// The view writes whole files, so a write takes back what a session did to the file while the user was being asked.
		before, beforeErr := h.ReadFile(a, path)
		waited, err := h.ask(a, "")
		if err != nil {
			return err
		}
		if waited {
			now, nowErr := h.ReadFile(a, path)
			if (beforeErr == nil) != (nowErr == nil) || !bytes.Equal(before, now) {
				return errors.New(h.messages().RepositoryFileChanged())
			}
		}
	}
	_, err := h.file(a, protocol.GitHostFileRequest{Op: protocol.GitHostWrite, Path: path, Data: data, Mode: uint32(perm)})
	if errors.Is(err, client.ErrConnectionLost) {
		// Only the answer may have been lost.
		if now, readErr := h.ReadFile(a, path); readErr == nil && bytes.Equal(now, data) {
			return nil
		}
	}
	return a.failure(err)
}

func (h *daemonHost) info(ctx context.Context, op protocol.GitHostFileOp, path string) (host.FileInfo, error) {
	resp, err := h.file(ctx, protocol.GitHostFileRequest{Op: op, Path: path})
	return host.FileInfo{Mode: fs.FileMode(resp.Mode), Size: resp.Size}, err
}

func (h *daemonHost) Stat(ctx context.Context, path string) (host.FileInfo, error) {
	return h.info(ctx, protocol.GitHostStat, path)
}

func (h *daemonHost) Lstat(ctx context.Context, path string) (host.FileInfo, error) {
	return h.info(ctx, protocol.GitHostLstat, path)
}

func (h *daemonHost) Readlink(ctx context.Context, path string) (string, error) {
	resp, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostReadlink, Path: path})
	return resp.Path, err
}

func (h *daemonHost) MkdirAll(ctx context.Context, path string, perm fs.FileMode) error {
	_, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostMkdirAll, Path: path, Mode: uint32(perm)})
	return err
}

func (h *daemonHost) MkdirTemp(ctx context.Context, pattern string) (string, error) {
	resp, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostMkdirTemp, Path: pattern})
	if err == nil {
		h.mu.Lock()
		h.temps = append(h.temps, strings.TrimRight(host.ToSlash(h.os, resp.Path), "/")+"/")
		h.mu.Unlock()
	}
	return resp.Path, err
}

// isTemp reports whether path is in a temporary directory made for the view.
func (h *daemonHost) isTemp(path string) bool {
	path = host.ToSlash(h.os, path)
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.temps, func(dir string) bool { return strings.HasPrefix(path, dir) })
}

func (h *daemonHost) RemoveAll(ctx context.Context, path string) error {
	_, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostRemoveAll, Path: path})
	return err
}

// changesCheckout reports whether cmd rewrites files or moves the branch under whoever works in the checkout, and in which directory. Committing, staging and working on other branches does neither.
func changesCheckout(cmd host.Command) (dir string, changes bool) {
	if cmd.Name != "git" && !strings.HasSuffix(strings.TrimSuffix(host.ToSlash("windows", cmd.Name), ".exe"), "/git") {
		return "", false
	}
	dir, args := cmd.Dir, cmd.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-C" && len(args) > 1 {
			dir, args = args[1], args[1:]
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return dir, false
	}
	has := func(options ...string) bool {
		return slices.ContainsFunc(args[1:], func(arg string) bool { return slices.Contains(options, arg) })
	}
	switch args[0] {
	case "am", "checkout", "cherry-pick", "clean", "merge", "pull", "rebase", "reset", "revert", "rm", "switch":
		return dir, !has("--cached")
	case "bisect":
		return dir, true
	case "commit":
		return dir, has("--amend")
	case "apply":
		return dir, !has("--cached", "--check")
	case "restore":
		return dir, has("--worktree") || !has("--staged")
	case "stash":
		return dir, !has("list", "show", "drop", "create", "store")
	case "submodule":
		return dir, has("update", "deinit")
	case "worktree":
		if has("remove") {
			// The checkout that goes away is the last argument, not the one git runs in.
			return args[len(args)-1], true
		}
	}
	return dir, false
}
