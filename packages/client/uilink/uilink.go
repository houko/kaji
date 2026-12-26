//go:build !js

// Package uilink is how the kaji command reaches a running desktop app on the same computer: HTTP on a Unix socket that only the user can open.
//
// macOS gives its Screen Recording and Accessibility permissions to a program, and the command is another program after each rollout. The app is not, so it does for the command what needs them.
//
// Note: why the app does it: see .agents/notes/implemented/bug-fix/2026-12-26-the-app-does-what-kaji-ui-may-not.md.
package uilink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DirectEnv marks a kaji command that the app runs, which must not ask the app again.
const DirectEnv = "KAJI_UI_DIRECT"

const (
	dialTimeout = 2 * time.Second
	maxRequest  = 1 << 20
	maxAnswer   = 256 << 20
)

// ErrNoLink reports an app that does not listen, as one from before this package.
var ErrNoLink = errors.New("the Kaji app does not take requests from the kaji command")

// Command is a kaji ui command for one window. Flags are complete, as in --name=Settings.
type Command struct {
	Window int      `json:"window"`
	Op     string   `json:"op"`
	Args   []string `json:"args,omitempty"`
	Flags  []string `json:"flags,omitempty"`
	Stdin  string   `json:"stdin,omitempty"`
}

// Result is what a command wrote and its exit code.
type Result struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Code   int    `json:"code"`
}

// App answers the requests, each on a goroutine of its own.
type App interface {
	// Windows returns the window numbers of the app.
	Windows() []int
	// Screenshot returns a PNG of a window.
	Screenshot(ctx context.Context, window int) ([]byte, error)
	Run(ctx context.Context, c Command) (Result, error)
}

// Dir is the folder of the sockets. It comes from the user's account and not from $HOME or $TMPDIR, which differ between an app and a shell over SSH.
func Dir() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return filepath.Join(u.HomeDir, "Library", "Application Support", "Kaji", "ui"), nil
}

func socket(dir string, pid int) string { return filepath.Join(dir, strconv.Itoa(pid)+".sock") }

// Serve answers requests to this process below dir until stop is called.
func Serve(dir string, app App) (stop func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// The folder is what keeps others out: the socket gets its own mode only after it exists.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	removeStale(dir)
	path := socket(dir, os.Getpid())
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	srv := &http.Server{Handler: handler(app), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return func() { _ = srv.Close() }, nil
}

// removeStale removes the sockets of apps that ended without doing it.
func removeStale(dir string) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.sock"))
	for _, path := range paths {
		c, err := net.DialTimeout("unix", path, dialTimeout)
		if err == nil {
			_ = c.Close()
		} else if refused(err) {
			_ = os.Remove(path)
		}
	}
}

func handler(app App) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /windows", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, app.Windows())
	})
	mux.HandleFunc("POST /screenshot", func(w http.ResponseWriter, r *http.Request) {
		window, err := strconv.Atoi(r.URL.Query().Get("window"))
		if err != nil {
			http.Error(w, "expected a window number", http.StatusBadRequest)
			return
		}
		png, err := app.Screenshot(r.Context(), window)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("POST /command", func(w http.ResponseWriter, r *http.Request) {
		var c Command
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(&c); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := app.Run(r.Context(), c)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		answer(w, res)
	})
	return mux
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Client asks the app with one process ID.
type Client struct{ http *http.Client }

// Dial returns a client for the app pid below dir. It connects with the first request.
func Dial(dir string, pid int) *Client {
	path := socket(dir, pid)
	return &Client{&http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: dialTimeout}
			c, err := d.DialContext(ctx, "unix", path)
			if err != nil && (errors.Is(err, os.ErrNotExist) || refused(err)) {
				return nil, ErrNoLink
			}
			return c, err
		},
	}}}
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://kaji"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return data, nil
	case http.StatusUnprocessableEntity:
		return nil, errors.New(strings.TrimSpace(string(data)))
	}
	return nil, fmt.Errorf("the Kaji app answered %s: %s", resp.Status, strings.TrimSpace(string(data)))
}

// Windows returns the window numbers of the app.
func (c *Client) Windows(ctx context.Context) ([]int, error) {
	data, err := c.do(ctx, http.MethodGet, "/windows", nil)
	if err != nil {
		return nil, err
	}
	var out []int
	return out, json.Unmarshal(data, &out)
}

// Screenshot returns a PNG of a window.
func (c *Client) Screenshot(ctx context.Context, window int) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/screenshot?window="+strconv.Itoa(window), nil)
}

// Run has the app run a command.
func (c *Client) Run(ctx context.Context, cmd Command) (Result, error) {
	body, err := json.Marshal(cmd)
	if err != nil {
		return Result{}, err
	}
	var res Result
	data, err := c.do(ctx, http.MethodPost, "/command", body)
	if err != nil {
		return res, err
	}
	return res, json.Unmarshal(data, &res)
}
