//go:build darwin && !ios

package uiserver

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// askAgain is how long System Settings stays unasked for after it was opened, so that a script that tries again does not keep opening it.
const askAgain = time.Minute

var (
	errNoWindow = errors.New("the Kaji app has no such window, run kaji ui windows")
	errNotGiven = errors.New("macOS has to allow Kaji to control the computer: turn on Kaji in the list that System Settings shows on that Mac, then try again. It is asked for the app and not for the kaji command, so updates of the command keep it")
)

type server struct {
	mu      sync.Mutex
	windows map[int]*core.Scope
	asked   time.Time
	// cli is the kaji command in the app, "" when there is none.
	cli func() string
	// allowed reports whether the app has Accessibility, and asks the user for it when it has not.
	allowed func(ctx context.Context, cx *core.Scope) (bool, error)
}

var app = newServer()

func newServer() *server {
	s := &server{windows: map[int]*core.Scope{}, cli: localdaemon.BundledCLI}
	s.allowed = s.accessibility
	return s
}

// Start takes requests of the kaji command until cx ends.
func Start(cx *core.Scope) {
	dir, err := uilink.Dir()
	if err == nil {
		var stop func()
		if stop, err = uilink.Serve(dir, app); err == nil {
			cx.Cleanup(stop)
			return
		}
	}
	slog.Warn("kaji ui cannot reach this app", "err", err)
}

// Window offers the window of cx to the kaji command while cx lives.
func Window(cx *core.Scope) {
	cx.Effect(func() {
		w, ok := cx.Env().NativeWindow()
		if !ok || w.Kind != core.NativeHandleAppKit {
			return
		}
		cx.Cleanup(app.add(int(w.Handle), cx))
	})
}

func (s *server) add(number int, cx *core.Scope) (remove func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.windows[number] = cx
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.windows, number)
	}
}

func (s *server) scope(number int) (*core.Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cx := s.windows[number]; cx != nil {
		return cx, nil
	}
	return nil, errNoWindow
}

func (s *server) Windows() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.windows))
}

// Screenshot needs no permission: macOS lets an app capture its own windows.
func (s *server) Screenshot(ctx context.Context, window int) ([]byte, error) {
	cx, err := s.scope(window)
	if err != nil {
		return nil, err
	}
	type picture struct {
		png []byte
		err error
	}
	return await(ctx, func(done func(picture)) {
		cx.Post(func() { cx.Capture(nil, func(png []byte, err error) { done(picture{png, err}) }) })
	}, func(p picture) ([]byte, error) { return p.png, p.err })
}

// await waits for the answer that start gets on the UI goroutine, which never comes when the window closes meanwhile.
func await[A, T any](ctx context.Context, start func(done func(A)), read func(A) (T, error)) (T, error) {
	ch := make(chan A, 1)
	start(func(a A) { ch <- a })
	select {
	case a := <-ch:
		return read(a)
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// Run runs the kaji command of the app. macOS asks for the permissions of a program at the app that started it, so the command has those of the app.
func (s *server) Run(ctx context.Context, c uilink.Command) (uilink.Result, error) {
	args, err := commandLine(c, os.Getpid())
	if err != nil {
		return uilink.Result{}, err
	}
	cx, err := s.scope(c.Window)
	if err != nil {
		return uilink.Result{}, err
	}
	cli := s.cli()
	if cli == "" {
		return uilink.Result{}, localdaemon.ErrNoDaemonBinary
	}
	if ok, err := s.allowed(ctx, cx); err != nil {
		return uilink.Result{}, err
	} else if !ok {
		return uilink.Result{}, errNotGiven
	}
	var stdout, stderr strings.Builder
	cmd := exec.CommandContext(ctx, cli, args...)
	// KAJI_NO_FORWARD keeps it from becoming the daemon's build.
	cmd.Env = append(os.Environ(), uilink.DirectEnv+"=1", "KAJI_NO_FORWARD=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(c.Stdin), &stdout, &stderr
	err = cmd.Run()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return uilink.Result{}, err
	}
	return uilink.Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: cmd.ProcessState.ExitCode()}, nil
}

// commandLine is the command line of c for the app pid. Nothing in c can make it another command than kaji ui.
func commandLine(c uilink.Command, pid int) ([]string, error) {
	switch c.Op {
	case "tree", "wait", "focus", "window", "action", "type", "set", "key", "click", "move", "drag", "scroll":
	default:
		return nil, errors.New("the Kaji app does not know kaji ui " + strconv.Quote(c.Op) + ", update the app")
	}
	args := []string{"ui", c.Op}
	for _, f := range c.Flags {
		if !strings.HasPrefix(f, "--") || f == "--" {
			return nil, errors.New("expected a flag, not " + strconv.Quote(f))
		}
		args = append(args, f)
	}
	args = append(args, "--pid="+strconv.Itoa(pid), "--window="+strconv.Itoa(c.Window), "--")
	return append(args, c.Args...), nil
}

func (s *server) accessibility(ctx context.Context, cx *core.Scope) (bool, error) {
	return await(ctx, func(done func(bool)) {
		cx.Post(func() {
			cx.PermissionStatus(core.PermissionAccessibility, func(p core.PermissionStatus) {
				if p.Allowed() || !s.ask() {
					done(p.Allowed())
					return
				}
				// Asking puts Kaji into the list in System Settings, so the user finds a switch and need not look for a file.
				cx.RequestPermission(core.PermissionAccessibility, func(p core.PermissionStatus) {
					if !p.Allowed() {
						cx.OpenPermissionSettings(core.PermissionAccessibility, func(bool) {})
					}
					done(p.Allowed())
				})
			})
		})
	}, func(ok bool) (bool, error) { return ok, nil })
}

// ask reports whether it is time to ask the user.
func (s *server) ask() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.asked) < askAgain {
		return false
	}
	s.asked = time.Now()
	return true
}
