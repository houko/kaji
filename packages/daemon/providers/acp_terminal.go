//go:build !js

package providers

import (
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// acpTerminal is one command an ACP agent runs through the client's terminal capability (terminal/create).
type acpTerminal struct {
	cmd       *exec.Cmd
	mu        sync.Mutex
	buf       []byte
	head      int
	truncated bool
	limit     int
	exitCode  *int
	signal    *string
	running   bool
	done      chan struct{}
}

func (t *acpTerminal) outputString() string {
	return string(t.buf[t.head:])
}

func (t *acpTerminal) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.limit > 0 {
		if len(p) >= t.limit {
			start := len(p) - t.limit
			for start < len(p) && !utf8.RuneStart(p[start]) {
				start++
			}
			keep := len(p) - start
			if cap(t.buf) < keep {
				t.buf = make([]byte, keep, min(t.limit*2, max(keep, t.limit)))
			} else {
				t.buf = t.buf[:keep]
			}
			copy(t.buf, p[start:])
			t.head = 0
			t.truncated = true
			return len(p), nil
		}
		// Compact before append would force a reallocation past 2*limit.
		if t.head > 0 && len(t.buf)+len(p) > cap(t.buf) {
			remaining := len(t.buf) - t.head
			copy(t.buf, t.buf[t.head:])
			t.buf = t.buf[:remaining]
			t.head = 0
		}
		if cap(t.buf) < len(t.buf)+len(p) {
			need := len(t.buf) + len(p)
			newCap := cap(t.buf) * 2
			if newCap < 4096 {
				newCap = 4096
			}
			maxCap := t.limit * 2
			if newCap > maxCap {
				newCap = max(maxCap, need)
			}
			if newCap < need {
				newCap = need
			}
			nb := make([]byte, len(t.buf), newCap)
			copy(nb, t.buf)
			t.buf = nb
		}
		t.buf = append(t.buf, p...)
		if len(t.buf)-t.head > t.limit {
			start := len(t.buf) - t.limit
			for start < len(t.buf) && !utf8.RuneStart(t.buf[start]) {
				start++
			}
			t.head = start
			t.truncated = true
			if t.head >= t.limit {
				remaining := len(t.buf) - t.head
				copy(t.buf, t.buf[t.head:])
				t.buf = t.buf[:remaining]
				t.head = 0
			}
		}
		return len(p), nil
	}
	if t.buf == nil && len(p) < 4096 {
		t.buf = make([]byte, 0, 4096)
	}
	t.buf = append(t.buf, p...)
	return len(p), nil
}

func (t *acpTerminal) exitStatus() map[string]any {
	if t.running {
		return nil
	}
	status := map[string]any{"exitCode": nil, "signal": nil}
	if t.exitCode != nil {
		status["exitCode"] = *t.exitCode
	}
	if t.signal != nil {
		status["signal"] = *t.signal
	}
	return status
}

// acpTerminals tracks the terminals created during one ACP turn; every terminal is killed when the turn ends.
type acpTerminals struct {
	mu  sync.Mutex
	m   map[string]*acpTerminal
	cwd string
	env []string
}

func newACPTerminals(cwd string, env []string) *acpTerminals {
	return &acpTerminals{m: make(map[string]*acpTerminal), cwd: cwd, env: env}
}

// handle serves terminal/create, terminal/output, terminal/wait_for_exit, terminal/kill and terminal/release, answering through reply (stdiorpc.Request.Reply).
func (ts *acpTerminals) handle(method string, raw json.RawMessage, reply func(result any, err error) error) {
	var params struct {
		TerminalID string   `json:"terminalId"`
		Command    string   `json:"command"`
		Args       []string `json:"args"`
		Cwd        string   `json:"cwd"`
		Env        []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"env"`
		OutputByteLimit int `json:"outputByteLimit"`
	}
	_ = json.Unmarshal(raw, &params)

	if method == "terminal/create" {
		tid, err := ts.create(params.Command, params.Args, params.Cwd, params.OutputByteLimit, func(env []string) []string {
			for _, e := range params.Env {
				env = append(env, e.Name+"="+e.Value)
			}
			return env
		})
		_ = reply(map[string]any{"terminalId": tid}, err)
		return
	}

	ts.mu.Lock()
	term := ts.m[params.TerminalID]
	ts.mu.Unlock()
	if term == nil {
		_ = reply(nil, errors.New("unknown terminal "+params.TerminalID))
		return
	}
	switch method {
	case "terminal/output":
		term.mu.Lock()
		res := map[string]any{"output": term.outputString(), "truncated": term.truncated}
		if st := term.exitStatus(); st != nil {
			res["exitStatus"] = st
		}
		term.mu.Unlock()
		_ = reply(res, nil)
	case "terminal/wait_for_exit":
		<-term.done
		term.mu.Lock()
		st := term.exitStatus()
		term.mu.Unlock()
		_ = reply(st, nil)
	case "terminal/kill":
		term.kill()
		_ = reply(map[string]any{}, nil)
	case "terminal/release":
		term.kill()
		ts.mu.Lock()
		delete(ts.m, params.TerminalID)
		ts.mu.Unlock()
		_ = reply(map[string]any{}, nil)
	default:
		_ = reply(nil, errors.New("method not supported: "+method))
	}
}

func (ts *acpTerminals) create(command string, args []string, cwd string, limit int, withEnv func([]string) []string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("terminal/create: empty command")
	}
	name, argv := command, args
	// A single string with spaces and no args is a shell command line.
	if len(args) == 0 && strings.ContainsAny(command, " \t") {
		if runtime.GOOS == "windows" {
			name, argv = "cmd", []string{"/C", command}
		} else {
			name, argv = "sh", []string{"-c", command}
		}
	}
	cmd := exec.Command(name, argv...)
	cmd.Dir = ts.cwd
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = withEnv(append([]string(nil), ts.env...))
	// The command runs in its own process group so kill also stops what a shell line starts (pipelines, background jobs); WaitDelay keeps Wait from blocking on a descendant that escaped the group but still holds the output pipe.
	isolateProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	term := &acpTerminal{cmd: cmd, limit: limit, running: true, done: make(chan struct{})}
	cmd.Stdout = term
	cmd.Stderr = term
	if err := cmd.Start(); err != nil {
		return "", err
	}
	tid := "term-" + uuid.NewString()[:8]
	ts.mu.Lock()
	ts.m[tid] = term
	ts.mu.Unlock()
	go func() {
		err := cmd.Wait()
		term.mu.Lock()
		term.running = false
		if cmd.ProcessState != nil {
			if code := cmd.ProcessState.ExitCode(); code >= 0 {
				term.exitCode = &code
			} else if err != nil {
				sig := "killed"
				term.signal = &sig
			}
		}
		term.mu.Unlock()
		close(term.done)
	}()
	return tid, nil
}

func (t *acpTerminal) kill() {
	t.mu.Lock()
	running := t.running
	t.mu.Unlock()
	if running {
		killProcessGroup(t.cmd)
	}
}

// closeAll kills every terminal still running when the turn ends.
func (ts *acpTerminals) closeAll() {
	ts.mu.Lock()
	terms := make([]*acpTerminal, 0, len(ts.m))
	for _, t := range ts.m {
		terms = append(terms, t)
	}
	ts.m = make(map[string]*acpTerminal)
	ts.mu.Unlock()
	for _, t := range terms {
		t.kill()
	}
}
