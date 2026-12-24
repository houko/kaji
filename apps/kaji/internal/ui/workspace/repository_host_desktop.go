//go:build !js && !ios && !android

package workspace

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var _ host.Host = (*daemonHost)(nil)

// daemonHost is the machine a workspace's daemon runs on, this one or another: the repository view reaches it only through the daemon, which confines it to the workspace's repository.
type daemonHost struct {
	app         *state.AppState
	workspaceID string
	os          string
	// language is the app's, for the host's own errors. The view calls the host from goroutines of its own, which must not read the app's signals.
	language atomic.Pointer[string]
	// hold waits until a change of the checkout at dir, or of the workspace's own when dir is empty, may be made, and returns why it may not. waited is set when the user was asked first.
	hold func(ctx context.Context, dir string) (waited bool, err error)
	// temps are the temporary directories made for the view, whose files are nobody else's.
	mu    sync.Mutex
	temps []string
}

func newDaemonHost(app *state.AppState, workspaceID string, hold func(context.Context, string) (bool, error)) *daemonHost {
	h := &daemonHost{app: app, workspaceID: workspaceID, os: app.ServerInfo.GetUntracked().OS, hold: hold}
	h.setLanguage(app.LanguagePref.GetUntracked())
	if h.os == "" {
		h.os = runtime.GOOS
	}
	return h
}

func (h *daemonHost) setLanguage(language string) { h.language.Store(&language) }

func (h *daemonHost) messages() locales.Messages { return locales.In(*h.language.Load()) }

func (h *daemonHost) OS() string { return h.os }

func (h *daemonHost) client() (*client.Client, error) {
	if cl := h.app.Client(); cl != nil {
		return cl, nil
	}
	return nil, errors.New(h.messages().DaemonNotConnected())
}

func (h *daemonHost) Run(ctx context.Context, cmd host.Command) (int, error) {
	if dir, changes := changesCheckout(cmd); changes {
		if _, err := h.hold(ctx, dir); err != nil {
			return -1, err
		}
	}
	cl, err := h.client()
	if err != nil {
		return -1, err
	}
	return cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: h.workspaceID, Program: cmd.Name, Args: cmd.Args, Dir: cmd.Dir, Env: cmd.Env, Stdin: cmd.Stdin}, cmd.Stdout, cmd.Stderr)
}

func (h *daemonHost) file(ctx context.Context, req protocol.GitHostFileRequest) (protocol.GitHostFileResponse, error) {
	cl, err := h.client()
	if err != nil {
		return protocol.GitHostFileResponse{}, err
	}
	req.WorkspaceID = h.workspaceID
	return cl.GitHostFile(ctx, req)
}

func (h *daemonHost) LookPath(ctx context.Context, name string) (string, error) {
	resp, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostLookPath, Path: name})
	return resp.Path, err
}

func (h *daemonHost) ReadFile(ctx context.Context, path string) ([]byte, error) {
	cl, err := h.client()
	if err != nil {
		return nil, err
	}
	return cl.GitHostReadFile(ctx, h.workspaceID, path)
}

func (h *daemonHost) WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	if len(data) > protocol.MaxGitHostInputBytes {
		return errors.New("the file is too large")
	}
	if !h.isTemp(path) {
		// The view writes whole files, so a write takes back what an agent did to the file while the user was being asked.
		before, beforeErr := h.ReadFile(ctx, path)
		waited, err := h.hold(ctx, "")
		if err != nil {
			return err
		}
		if waited {
			now, nowErr := h.ReadFile(ctx, path)
			if (beforeErr == nil) != (nowErr == nil) || !bytes.Equal(before, now) {
				return errors.New(h.messages().RepositoryFileChanged())
			}
		}
	}
	_, err := h.file(ctx, protocol.GitHostFileRequest{Op: protocol.GitHostWrite, Path: path, Data: data, Mode: uint32(perm)})
	return err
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
