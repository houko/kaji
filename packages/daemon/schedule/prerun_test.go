//go:build unix && !js

package schedule

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func hookInput() protocol.ScheduleHookInput {
	return protocol.ScheduleHookInput{ScheduleID: "sched-1", Name: "CI watch", RunID: "run-1", FiredAt: "2026-12-03T09:00:00Z"}
}

func TestRunPreRunExitCodes(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	cases := []struct {
		name, command string
		decision      string
		exitCode      int
		reason        string
	}{
		{name: "exit 0 runs", command: "echo ok", decision: protocol.ScheduleHookRun, exitCode: 0},
		{name: "exit 2 skips", command: "echo nothing new; exit 2", decision: protocol.ScheduleHookSkip, exitCode: 2},
		{name: "other exit blocks", command: "echo boom >&2; exit 3", decision: protocol.ScheduleHookBlock, exitCode: 3, reason: "pre-run command exited with code 3: boom"},
		{name: "missing script blocks", command: "./does-not-exist.sh", decision: protocol.ScheduleHookBlock, exitCode: 127, reason: "pre-run command exited with code 127"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: c.command}, hookInput(), t.TempDir(), nil)
			if res.Decision != c.decision || res.ExitCode != c.exitCode {
				t.Fatalf("decision %q exit %d, want %q exit %d (reason %q)", res.Decision, res.ExitCode, c.decision, c.exitCode, reason)
			}
			if !strings.HasPrefix(reason, c.reason) || (c.reason == "" && reason != "") {
				t.Fatalf("reason %q, want prefix %q", reason, c.reason)
			}
		})
	}
}

func TestRunPreRunGetsContextEnvAndCwd(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	in := hookInput()
	in.WorkingDir = dir
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `cat > stdin.json; printf '%s|%s' "$KAJI_TEST_VAR" "$(pwd -P)"`}, in, dir, map[string]string{"KAJI_TEST_VAR": "from-workspace"})
	if res.Decision != protocol.ScheduleHookRun {
		t.Fatalf("decision %q: %s", res.Decision, reason)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if res.StdoutTail != "from-workspace|"+real {
		t.Fatalf("stdout %q", res.StdoutTail)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "stdin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.ScheduleHookInput
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("stdin is not JSON: %q", raw)
	}
	if got != in {
		t.Fatalf("stdin context %+v, want %+v", got, in)
	}
}

// A POSIX shell's syntax error exits 2, which must fail the run instead of reading as a skip.
func TestRunPreRunSyntaxErrorBlocks(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `touch ran; if then fi "`}, hookInput(), dir, nil)
	if res.Decision != protocol.ScheduleHookBlock || !strings.HasPrefix(reason, "pre-run command has a shell syntax error") {
		t.Fatalf("decision %q reason %q", res.Decision, reason)
	}
	if res.Transient {
		t.Fatal("a syntax error is never transient")
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("the command ran despite its syntax error")
	}
}

func TestRunPreRunTimeoutKillsProcessGroup(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	started := time.Now()
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: `sleep 30 & echo $! > child.pid; wait`, TimeoutMs: 400}, hookInput(), dir, nil)
	if res.Decision != protocol.ScheduleHookBlock || res.ExitCode != -1 || !strings.HasPrefix(reason, "pre-run command timed out after 400ms") {
		t.Fatalf("decision %q exit %d reason %q", res.Decision, res.ExitCode, reason)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("timeout took %s", took)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("background child %d survived the timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRunPreRunMissingCwdBlocks(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	res, reason := runPreRun(context.Background(), protocol.ScheduleHook{Command: "true"}, hookInput(), filepath.Join(t.TempDir(), "gone"), nil)
	if res.Decision != protocol.ScheduleHookBlock || !strings.HasPrefix(reason, "pre-run command could not start") {
		t.Fatalf("decision %q reason %q", res.Decision, reason)
	}
}

func TestRunPreRunCapsOutput(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	res, _ := runPreRun(context.Background(), protocol.ScheduleHook{Command: `i=0; while [ $i -lt 2000 ]; do echo "line $i"; i=$((i+1)); done; echo last`}, hookInput(), t.TempDir(), nil)
	if len(res.StdoutTail) > protocol.ScheduleHookOutputLimit || !strings.HasSuffix(res.StdoutTail, "last\n") {
		t.Fatalf("stdout tail of %d bytes ends %q", len(res.StdoutTail), res.StdoutTail[len(res.StdoutTail)-10:])
	}
}

func TestTailBufferKeepsValidTail(t *testing.T) {
	b := &tailBuffer{limit: 4}
	_, _ = b.Write([]byte("ab"))
	_, _ = b.Write([]byte("c日"))
	// "c日" is 4 bytes; the cut keeps them and drops "ab".
	if got := b.String(); got != "c日" {
		t.Fatalf("tail %q", got)
	}
	_, _ = b.Write([]byte("z"))
	if got := b.String(); got != "日z" {
		t.Fatalf("tail %q", got)
	}
	_, _ = b.Write([]byte("y"))
	// The cut splits 日, whose remaining bytes are dropped.
	if got := b.String(); got != "zy" {
		t.Fatalf("tail %q", got)
	}
}

func TestIsTransientHookFailure(t *testing.T) {
	for stderr, want := range map[string]bool{
		"":                                       false,
		"gh: API rate limit exceeded":            true,
		"read tcp: ECONNRESET":                   true,
		"curl: (6) Could not resolve host: x.io": true,
		"HTTP 503 from upstream":                 true,
		"504 Gateway Timeout":                    true,
		"HTTP 401: Bad credentials":              false,
		"sh: 1: Syntax error: unexpected EOF":    false,
		"exit status 1":                          false,
	} {
		if got := isTransientHookFailure(stderr); got != want {
			t.Errorf("isTransientHookFailure(%q) = %v, want %v", stderr, got, want)
		}
	}
}

func TestShouldEscalateTransient(t *testing.T) {
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	o := store.ScheduleHookOutage{FirstFailedAt: start}
	if shouldEscalateTransient(o, start.Add(23*time.Hour)) {
		t.Fatal("escalated before the outage lasted a day")
	}
	if !shouldEscalateTransient(o, start.Add(24*time.Hour)) {
		t.Fatal("did not escalate after a day")
	}
	o.LastEscalatedAt = start.Add(24 * time.Hour)
	if shouldEscalateTransient(o, start.Add(30*time.Hour)) {
		t.Fatal("escalated twice within a day")
	}
	if !shouldEscalateTransient(o, start.Add(48*time.Hour)) {
		t.Fatal("did not escalate again a day later")
	}
}
