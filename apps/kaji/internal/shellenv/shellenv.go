//go:build !js && !windows && !ios && !android

// Package shellenv gives an app launched from the Finder, the Dock or a desktop entry the environment of the user's login shell, as Paseo's login-shell-env (adapted from VS Code's shellEnv) does, so the daemon, provider CLIs, git and gh see the PATH a terminal would.
package shellenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout bounds every attempt together; KAJI_SHELL_ENV_TIMEOUT_MS overrides it.
const DefaultTimeout = 30 * time.Second

const timeoutEnvKey = "KAJI_SHELL_ENV_TIMEOUT_MS"

// skippedVars describe the probe shell itself rather than the user's environment.
var skippedVars = map[string]bool{"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true}

type attempt struct {
	kind  string // "interactive" | "non-interactive"
	argv0 string
	args  []string
}

// Result reports what Apply did.
type Result struct {
	Applied     bool
	Skipped     string // why nothing ran: "terminal", "unsupported-shell"
	Attempt     string
	PathBefore  string
	PathAfter   string
	Duration    time.Duration
	Err         error
	ShellPath   string
	ChangedVars int
}

// NeedsResolve reports whether this process lacks a terminal's environment: a process started from a terminal already has TERM.
func NeedsResolve() bool {
	term := os.Getenv("TERM")
	return term == "" || term == "dumb"
}

// Apply runs the user's login shell, reads its environment and merges it into this process's environment. On failure the inherited environment stays as it was.
func Apply(logger *slog.Logger) Result {
	if logger == nil {
		logger = slog.Default()
	}
	res := Result{PathBefore: os.Getenv("PATH")}
	if !NeedsResolve() {
		res.Skipped = "terminal"
		return res
	}
	shell := systemShell()
	res.ShellPath = shell
	attempts, command, mark := shellCommand(shell)
	if attempts == nil {
		res.Skipped = "unsupported-shell"
		logger.Info("login-shell-env skipped", "shell", shell, "reason", res.Skipped)
		return res
	}
	total := timeoutFromEnv()
	started := time.Now()
	var lastErr error
	for i, at := range attempts {
		budget := total - time.Since(started)
		if len(attempts) > 1 && i == 0 {
			budget = total / 2
		}
		if budget <= 0 {
			break
		}
		env, err := run(shell, at, command, mark, budget)
		if err != nil {
			lastErr = err
			logger.Warn("login-shell-env attempt failed", "shell", shell, "attempt", at.kind, "err", err)
			continue
		}
		res.ChangedVars = merge(env)
		res.Applied = true
		res.Attempt = at.kind
		break
	}
	res.Duration = time.Since(started)
	res.PathAfter = os.Getenv("PATH")
	if !res.Applied {
		if lastErr == nil {
			lastErr = errors.New("login shell timed out")
		}
		res.Err = lastErr
		logger.Warn("login-shell-env failed; keeping inherited env", "shell", shell, "err", lastErr, "duration", res.Duration)
		return res
	}
	logger.Info("login-shell-env applied", "shell", shell, "attempt", res.Attempt, "duration", res.Duration, "pathChanged", res.PathBefore != res.PathAfter)
	return res
}

func timeoutFromEnv() time.Duration {
	if raw := os.Getenv(timeoutEnvKey); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return DefaultTimeout
}

func systemShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	if u, err := user.Current(); err == nil {
		if s := loginShellOf(u.Username); s != "" && s != "/bin/false" {
			return s
		}
	}
	if runtime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	return "/bin/bash"
}

// loginShellOf reads the user's shell from /etc/passwd where it lists the user.
func loginShellOf(name string) string {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return ""
	}
	defer f.Close()

	// Stream /etc/passwd through a fixed stack buffer to avoid allocating the entire file on the heap.
	var buf [8192]byte
	pending := 0
	for {
		n, readErr := f.Read(buf[pending:])
		data := buf[:pending+n]
		for {
			nl := bytes.IndexByte(data, '\n')
			if nl < 0 {
				break
			}
			if shell, ok := matchPasswdLine(data[:nl], name); ok {
				return shell
			}
			data = data[nl+1:]
		}
		if readErr != nil {
			if readErr == io.EOF && len(data) > 0 {
				if shell, ok := matchPasswdLine(data, name); ok {
					return shell
				}
			}
			return ""
		}
		if len(data) == len(buf) {
			// Line longer than 8 KiB: skip remainder of this line.
			pending = 0
			continue
		}
		pending = copy(buf[:], data)
	}
}

func matchPasswdLine(line []byte, name string) (string, bool) {
	if len(line) <= len(name) || line[len(name)] != ':' {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		if line[i] != name[i] {
			return "", false
		}
	}
	// Extract the 7th colon-separated field (index 6).
	rest := line[len(name)+1:]
	for colons := 1; colons < 6; colons++ {
		c := bytes.IndexByte(rest, ':')
		if c < 0 {
			return "", true
		}
		rest = rest[c+1:]
	}
	if c := bytes.IndexByte(rest, ':'); c >= 0 {
		rest = rest[:c]
	}
	return string(rest), true
}

// shellCommand returns the attempts and the command printing the environment, NUL-separated, between two markers. Shells whose syntax it cannot speak return nil attempts.
func shellCommand(shell string) ([]attempt, string, string) {
	mark := newMark()
	name := filepath.Base(shell)
	command := fmt.Sprintf("printf '%%s' '%s'; command env -0; printf '%%s' '%s'", mark, mark)
	switch name {
	case "tcsh", "csh":
		command = fmt.Sprintf("printf '%%s' '%s'; env -0; printf '%%s' '%s'", mark, mark)
		return []attempt{
			{kind: "interactive", args: []string{"-ic"}},
			{kind: "non-interactive", argv0: "-" + name, args: []string{"-c"}},
		}, command, mark
	case "fish":
		return []attempt{
			{kind: "interactive", args: []string{"-i", "-l", "-c"}},
			{kind: "non-interactive", args: []string{"-l", "-c"}},
		}, command, mark
	case "nu", "pwsh", "powershell", "xonsh", "elvish":
		return nil, "", mark
	default:
		return []attempt{
			{kind: "interactive", args: []string{"-i", "-l", "-c"}},
			{kind: "non-interactive", args: []string{"-l", "-c"}},
		}, command, mark
	}
}

func newMark() string {
	var raw [6]byte
	_, _ = rand.Read(raw[:])
	var dst [7 + 12]byte
	copy(dst[:7], "KAJIENV")
	hex.Encode(dst[7:], raw[:])
	return string(dst[:])
}

func run(shell string, at attempt, command, mark string, timeout time.Duration) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, append(append([]string(nil), at.args...), command)...)
	if at.argv0 != "" {
		cmd.Args[0] = at.argv0
	}
	cmd.Stdin = nil
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s attempt timed out after %s", at.kind, timeout)
	}
	// ErrWaitDelay is a shell that succeeded, while a program its profile left in the background still holds the output.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return nil, fmt.Errorf("%s attempt: %w: %s", at.kind, err, truncate(stderr.String(), 500))
	}
	return parse(stdout.Bytes(), mark)
}

// parse extracts the NUL-separated KEY=VALUE list between the two markers; rc-file output around it is ignored.
func parse(out []byte, mark string) (map[string]string, error) {
	var markStack [64]byte
	var m []byte
	if len(mark) <= len(markStack) {
		n := copy(markStack[:], mark)
		m = markStack[:n]
	} else {
		m = []byte(mark)
	}
	start := bytes.Index(out, m)
	if start < 0 {
		return nil, errors.New("login shell output did not contain the environment marker")
	}
	bodyBytes := out[start+len(m):]
	end := bytes.LastIndex(bodyBytes, m)
	if end < 0 {
		return nil, errors.New("login shell output was cut before the closing marker")
	}
	bodyBytes = bodyBytes[:end]

	// Convert the captured marker body to a single string once so every KEY and VALUE is a zero-alloc substring slice.
	body := string(bodyBytes)
	count := 1
	for i := 0; i < len(body); i++ {
		if body[i] == 0 {
			count++
		}
	}
	env := make(map[string]string, count)
	for len(body) > 0 {
		var entry string
		if nul := strings.IndexByte(body, 0); nul < 0 {
			entry, body = body, ""
		} else {
			entry, body = body[:nul], body[nul+1:]
		}
		if len(entry) == 0 {
			continue
		}
		eq := strings.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		env[entry[:eq]] = entry[eq+1:]
	}
	if len(env) == 0 || env["PATH"] == "" {
		return nil, errors.New("login shell environment has no PATH")
	}
	return env, nil
}

// merge sets every resolved variable that differs from this process's, and returns how many changed.
func merge(env map[string]string) int {
	changed := 0
	for k, v := range env {
		if skippedVars[k] {
			continue
		}
		if cur, ok := os.LookupEnv(k); ok && cur == v {
			continue
		}
		if err := os.Setenv(k, v); err == nil {
			changed++
		}
	}
	return changed
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "...(truncated)"
	}
	return s
}
