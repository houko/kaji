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
	"unsafe"

	"github.com/google/uuid"
)

const acpTerminalSlabSize = 32 * 1024

// acpTerminalMaxOutput is how much of a command's output is kept, its end, when the agent asks for more or sets no limit.
const acpTerminalMaxOutput = 4 << 20

// acpTerminal is one command an ACP agent runs through the client's terminal capability (terminal/create).
type acpTerminal struct {
	cmd       *exec.Cmd
	mu        sync.Mutex
	buf       []byte   // limited mode: lazy slice up to limit, circular ring once truncated
	head      int      // limited mode: ring read head once truncated
	chunks    [][]byte // unlimited mode: non-copying slabs
	totalLen  int      // unlimited mode: total buffered bytes across chunks
	truncated bool
	limit     int
	exitCode  *int
	signal    *string
	running   bool
	done      chan struct{}
}

func (t *acpTerminal) outputString() string {
	if t.limit > 0 {
		if !t.truncated {
			return string(t.buf)
		}
		p1 := t.buf[t.head:]
		p2 := t.buf[:t.head]
		skip := 0
		n := len(t.buf)
		for skip < n {
			var c byte
			if skip < len(p1) {
				c = p1[skip]
			} else {
				c = p2[skip-len(p1)]
			}
			if utf8.RuneStart(c) {
				break
			}
			skip++
		}
		if skip >= len(p1) {
			p2 = p2[skip-len(p1):]
			p1 = nil
		} else {
			p1 = p1[skip:]
		}
		total := len(p1) + len(p2)
		if total == 0 {
			return ""
		}
		out := make([]byte, total)
		off := copy(out, p1)
		copy(out[off:], p2)
		return unsafe.String(unsafe.SliceData(out), total)
	}
	if t.totalLen == 0 {
		return ""
	}
	if len(t.chunks) == 1 {
		return string(t.chunks[0])
	}
	out := make([]byte, t.totalLen)
	off := 0
	for _, c := range t.chunks {
		off += copy(out[off:], c)
	}
	return unsafe.String(unsafe.SliceData(out), t.totalLen)
}

func (t *acpTerminal) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.limit > 0 {
		if len(p) >= t.limit {
			if cap(t.buf) < t.limit {
				t.buf = make([]byte, t.limit)
			} else {
				t.buf = t.buf[:t.limit]
			}
			copy(t.buf, p[len(p)-t.limit:])
			t.head = 0
			t.truncated = true
			return len(p), nil
		}
		if !t.truncated {
			need := len(t.buf) + len(p)
			if need <= t.limit {
				if cap(t.buf) < need {
					nextCap := min(t.limit, max(need, 4096))
					if cap(t.buf) > 0 {
						nextCap = min(t.limit, max(cap(t.buf)*4, need))
					}
					nb := make([]byte, len(t.buf), nextCap)
					copy(nb, t.buf)
					t.buf = nb
				}
				t.buf = append(t.buf, p...)
				return len(p), nil
			}
			// Transition once into an exact-size circular ring of length t.limit.
			keepOld := t.limit - len(p)
			if cap(t.buf) >= t.limit {
				oldLen := len(t.buf)
				t.buf = t.buf[:t.limit]
				if keepOld > 0 {
					copy(t.buf[:keepOld], t.buf[oldLen-keepOld:oldLen])
				}
			} else {
				ring := make([]byte, t.limit)
				if keepOld > 0 {
					copy(ring[:keepOld], t.buf[len(t.buf)-keepOld:])
				}
				t.buf = ring
			}
			copy(t.buf[keepOld:], p)
			t.head = 0
			t.truncated = true
			return len(p), nil
		}
		first := min(len(p), t.limit-t.head)
		copy(t.buf[t.head:], p[:first])
		if rem := len(p) - first; rem > 0 {
			copy(t.buf, p[first:])
		}
		t.head += len(p)
		if t.head >= t.limit {
			t.head -= t.limit
		}
		return len(p), nil
	}

	// Unlimited mode: append into fixed slabs without ever recopying previous output.
	rem := p
	for len(rem) > 0 {
		if len(t.chunks) == 0 || len(t.chunks[len(t.chunks)-1]) == cap(t.chunks[len(t.chunks)-1]) {
			slabCap := acpTerminalSlabSize
			if len(t.chunks) == 0 {
				slabCap = max(4096, min(len(rem), acpTerminalSlabSize))
			} else if len(t.chunks) == 1 {
				slabCap = max(16*1024, min(len(rem), acpTerminalSlabSize))
			}
			if len(rem) > slabCap {
				slabCap = len(rem)
			}
			t.chunks = append(t.chunks, make([]byte, 0, slabCap))
		}
		lastIdx := len(t.chunks) - 1
		cur := t.chunks[lastIdx]
		avail := cap(cur) - len(cur)
		take := min(len(rem), avail)
		t.chunks[lastIdx] = append(cur, rem[:take]...)
		rem = rem[take:]
	}
	t.totalLen += len(p)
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
	if limit <= 0 || limit > acpTerminalMaxOutput {
		limit = acpTerminalMaxOutput
	}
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
