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
	output    string
	truncated bool
	limit     int
	exitCode  *int
	signal    *string
	running   bool
	done      chan struct{}
}

func (t *acpTerminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.output += string(p)
	if t.limit > 0 && len(t.output) > t.limit {
		start := len(t.output) - t.limit
		for start < len(t.output) && !utf8.RuneStart(t.output[start]) {
			start++
		}
		t.output = t.output[start:]
		t.truncated = true
	}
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
	mu   sync.Mutex
	m    map[string]*acpTerminal
	cwd  string
	env  []string
	send func(any) error
}

func newACPTerminals(cwd string, env []string, send func(any) error) *acpTerminals {
	return &acpTerminals{m: make(map[string]*acpTerminal), cwd: cwd, env: env, send: send}
}

func (ts *acpTerminals) reply(id json.RawMessage, result any, err error) {
	if err != nil {
		_ = ts.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
		return
	}
	_ = ts.send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// handle serves terminal/create, terminal/output, terminal/wait_for_exit, terminal/kill and terminal/release.
func (ts *acpTerminals) handle(method string, id, raw json.RawMessage) {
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
		ts.reply(id, map[string]any{"terminalId": tid}, err)
		return
	}

	ts.mu.Lock()
	term := ts.m[params.TerminalID]
	ts.mu.Unlock()
	if term == nil {
		ts.reply(id, nil, errors.New("unknown terminal "+params.TerminalID))
		return
	}
	switch method {
	case "terminal/output":
		term.mu.Lock()
		res := map[string]any{"output": term.output, "truncated": term.truncated}
		if st := term.exitStatus(); st != nil {
			res["exitStatus"] = st
		}
		term.mu.Unlock()
		ts.reply(id, res, nil)
	case "terminal/wait_for_exit":
		<-term.done
		term.mu.Lock()
		st := term.exitStatus()
		term.mu.Unlock()
		ts.reply(id, st, nil)
	case "terminal/kill":
		term.kill()
		ts.reply(id, map[string]any{}, nil)
	case "terminal/release":
		term.kill()
		ts.mu.Lock()
		delete(ts.m, params.TerminalID)
		ts.mu.Unlock()
		ts.reply(id, map[string]any{}, nil)
	default:
		ts.reply(id, nil, errors.New("method not supported: "+method))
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
