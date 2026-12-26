//go:build !js

package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// transientEscalation is how long a streak of transient gate failures stays quiet before it alerts, and the least time between two such alerts.
const transientEscalation = 24 * time.Hour

// syntaxCheckTimeout bounds the shell's parse-only pass over the gate command.
const syntaxCheckTimeout = 5 * time.Second

// transientHookTokens are lower-case stderr fragments of passing network, upstream or rate-limit failures, ported from Cindy's TRANSIENT_PRECHECK_STDERR_TOKENS.
var transientHookTokens = []string{
	"rate limit",
	"unexpected end of json input",
	"unexpected eof",
	"econnreset",
	"etimedout",
	"econnrefused",
	"enotfound",
	"eai_again",
	"socket hang up",
	"tls handshake",
	"i/o timeout",
	"connection reset",
	"could not resolve host",
	"temporary failure in name resolution",
	"http 502",
	"http 503",
	"http 504",
	"502 bad gateway",
	"503 service unavailable",
	"504 gateway timeout",
}

// persistentHookTokens mark failures that need the user even when a transient token also matches (Cindy's PERSISTENT_PRECHECK_STDERR_TOKENS).
var persistentHookTokens = []string{
	"unexpected eof while looking for",
	"syntax error",
	"unterminated quoted string",
}

func containsFoldASCIILower(s, lowerNeedle string) bool {
	m := len(lowerNeedle)
	if m == 0 {
		return true
	}
	n := len(s)
	if n < m {
		return false
	}
	first := lowerNeedle[0]
	limit := n - m
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < m; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// isTransientHookFailure reports whether a blocked gate's stderr looks like a passing failure that a later run can get past on its own. Syntax and auth errors are not transient.
func isTransientHookFailure(stderr string) bool {
	if stderr == "" {
		return false
	}
	for _, tok := range persistentHookTokens {
		if containsFoldASCIILower(stderr, tok) {
			return false
		}
	}
	for _, tok := range transientHookTokens {
		if containsFoldASCIILower(stderr, tok) {
			return true
		}
	}
	return false
}

// shouldEscalateTransient reports whether a transient gate outage has gone on long enough to alert: a day after it began, then at most once a day.
func shouldEscalateTransient(o store.ScheduleHookOutage, now time.Time) bool {
	anchor := o.LastEscalatedAt
	if anchor.IsZero() {
		anchor = o.FirstFailedAt
	}
	return !anchor.IsZero() && now.Sub(anchor) >= transientEscalation
}

// hookShell returns the shell that runs a gate command with its arguments, and the arguments of the parse-only pass over it (nil where the shell has none). POSIX gates run without login startup files so unrelated user profile failures cannot change gate results.
func hookShell(command string) (shell string, runArgs, checkArgs []string) {
	if runtime.GOOS == "windows" {
		shell = os.Getenv("ComSpec")
		if shell == "" {
			shell = "cmd.exe"
		}
		return shell, []string{"/C", command}, nil
	}
	shell = strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/sh"
	}
	return shell, []string{"-c", command}, []string{"-n", "-c", command}
}

// hookEnviron is the daemon environment with the workspace environment laid over it.
func hookEnviron(env map[string]string) []string {
	out := os.Environ()
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	buf   []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		if cap(b.buf) < b.limit {
			b.buf = make([]byte, b.limit)
		} else {
			b.buf = b.buf[:b.limit]
		}
		copy(b.buf, p[len(p)-b.limit:])
		return len(p), nil
	}
	if over := len(b.buf) + len(p) - b.limit; over > 0 {
		n := copy(b.buf, b.buf[over:])
		b.buf = b.buf[:n]
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

// String returns the tail as text, dropping a character the cut split.
func (b *tailBuffer) String() string {
	return strings.ToValidUTF8(string(b.buf), "")
}

func newTailBuffer() *tailBuffer { return &tailBuffer{limit: protocol.ScheduleHookOutputLimit} }

// hookCommand builds a gate process in its own process group, so cancelling ctx kills everything the command started.
func hookCommand(ctx context.Context, shell string, args []string, cwd string, environ []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = cwd
	cmd.Env = environ
	providers.IsolateProcessGroup(cmd)
	cmd.Cancel = func() error {
		providers.KillProcessGroup(cmd)
		return nil
	}
	// A grandchild that inherited the output pipes must not keep Wait blocked after the kill.
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// runPreRun runs a schedule's gate with the run context on stdin and maps its outcome, as Claude Code hooks do: exit 0 runs the round, exit 2 skips it, and a shell syntax error, any other exit, a timeout or a failure to start blocks it (fail-closed). For a blocked gate it also returns the reason recorded as the run's error. The syntax pass comes first because a POSIX shell's syntax error also exits 2, which would otherwise read as a skip.
func runPreRun(ctx context.Context, hook protocol.ScheduleHook, in protocol.ScheduleHookInput, cwd string, env map[string]string) (protocol.ScheduleHookResult, string) {
	started := time.Now()
	res := protocol.ScheduleHookResult{ExitCode: -1, Decision: protocol.ScheduleHookBlock}
	if hook.TimeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(hook.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	done := func(reason string) (protocol.ScheduleHookResult, string) {
		res.DurationMs = time.Since(started).Milliseconds()
		return res, reason
	}
	shell, runArgs, checkArgs := hookShell(hook.Command)
	environ := hookEnviron(env)

	if checkArgs != nil {
		checkCtx, cancel := context.WithTimeout(ctx, syntaxCheckTimeout)
		stderr := newTailBuffer()
		cmd := hookCommand(checkCtx, shell, checkArgs, cwd, environ)
		cmd.Stderr = stderr
		err := cmd.Run()
		checkErr := checkCtx.Err()
		cancel()
		var exitErr *exec.ExitError
		// Only a parse pass that ran to completion and rejected the command is a verdict; one that could not start or ran out of time leaves the real run to report the problem.
		if errors.As(err, &exitErr) && checkErr == nil {
			res.StderrTail = stderr.String()
			reason := "pre-run command has a shell syntax error"
			if line := firstLine(res.StderrTail); line != "" {
				reason += ": " + line
			}
			return done(reason)
		}
	}

	payload, err := json.Marshal(in)
	if err != nil {
		return done(err.Error())
	}
	stdout, stderr := newTailBuffer(), newTailBuffer()
	cmd := hookCommand(ctx, shell, runArgs, cwd, environ)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	runErr := cmd.Run()
	res.StdoutTail = stdout.String()
	res.StderrTail = stderr.String()

	var exitErr *exec.ExitError
	switch {
	case runErr == nil:
		res.ExitCode = 0
		res.Decision = protocol.ScheduleHookRun
		return done("")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return done(fmt.Sprintf("pre-run command timed out after %s", time.Duration(hook.TimeoutMs)*time.Millisecond))
	case ctx.Err() != nil:
		return done("pre-run command was cancelled")
	case errors.As(runErr, &exitErr) && exitErr.ExitCode() >= 0:
		res.ExitCode = exitErr.ExitCode()
		if res.ExitCode == 2 {
			res.Decision = protocol.ScheduleHookSkip
			return done("")
		}
		res.Transient = isTransientHookFailure(res.StderrTail)
		reason := fmt.Sprintf("pre-run command exited with code %d", res.ExitCode)
		if line := firstLine(res.StderrTail); line != "" {
			reason += ": " + line
		}
		return done(reason)
	case errors.As(runErr, &exitErr):
		return done("pre-run command was terminated: " + exitErr.String())
	default:
		return done("pre-run command could not start: " + runErr.Error())
	}
}

// RunCheck runs command in cwd as a pre-run gate runs and returns its exit code with the last limit bytes it printed. The code is -1 when it could not start or did not end within timeout, and the output then says so.
func RunCheck(ctx context.Context, command, cwd string, env map[string]string, timeout time.Duration, limit int) (exitCode int, output string) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell, args, _ := hookShell(command)
	out := &tailBuffer{limit: limit}
	cmd := hookCommand(runCtx, shell, args, cwd, hookEnviron(env))
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String()
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return -1, strings.TrimSpace(out.String() + fmt.Sprintf("\nstopped after %s", timeout))
	case errors.As(err, &exitErr):
		return exitErr.ExitCode(), out.String()
	}
	return -1, err.Error()
}
