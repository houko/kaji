//go:build !js

// Package msp speaks the Muse Session Protocol: line-delimited JSON-RPC 2.0 frames over the stdio of `muse serve`. Ported from Paseo plugins/muse-provider/server/connection.ts and wire.ts.
package msp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Fingerprint is the MSP schema fingerprint the client was written against; a host reporting another one still works but may differ in shape.
const Fingerprint = "sha256:e0e163db6ccf00dbe68402ce55d6319b3edc33c421f31e9583b587b2de8a118f"

// Error is a failed MSP request or a host failure, classified by Kind as Muse reports it.
type Error struct {
	Kind    string
	Message string
	Reason  string
}

func (e *Error) Error() string { return "muse: " + e.Message }

// IsKind reports whether err is an MSP error of the given kind.
func IsKind(err error, kind string) bool {
	var me *Error
	return errors.As(err, &me) && me.Kind == kind
}

// Notification is a server-initiated frame without an id.
type Notification struct {
	Method string
	Params json.RawMessage
}

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    *struct {
			Kind   string `json:"kind"`
			Reason string `json:"reason"`
		} `json:"data,omitempty"`
	} `json:"error,omitempty"`
}

// Options configure how `muse serve` is started.
type Options struct {
	// Binary is the muse executable.
	Binary string
	// ServeArgs follow the `serve` subcommand.
	ServeArgs []string
	Cwd       string
	// Env is added to the daemon's environment.
	Env map[string]string
	// Timeout bounds each request; zero means 10 seconds.
	Timeout time.Duration
}

// Conn is one running `muse serve` host.
type Conn struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	timeout time.Duration

	writeMu sync.Mutex
	mu      sync.Mutex
	seq     int64
	pending map[int64]chan frame
	failure error
	closing bool

	notify    chan Notification
	exited    chan struct{}
	stderrMu  sync.Mutex
	stderrBuf []byte
}

// Start launches `muse serve` and begins reading frames. Call Initialize before any other request.
func Start(opts Options) (*Conn, error) {
	args := append([]string{"serve"}, opts.ServeArgs...)
	cmd := exec.Command(opts.Binary, args...)
	cmd.Dir = opts.Cwd
	cmd.Env = os.Environ()
	for k, v := range opts.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	c := &Conn{
		cmd:     cmd,
		stdin:   stdin,
		timeout: opts.Timeout,
		pending: make(map[int64]chan frame),
		notify:  make(chan Notification, 256),
		exited:  make(chan struct{}),
	}
	if c.timeout == 0 {
		c.timeout = 10 * time.Second
	}
	cmd.Stderr = stderrTail{c}
	if err := cmd.Start(); err != nil {
		return nil, &Error{Kind: "spawn", Message: err.Error()}
	}
	go c.read(stdout)
	return c, nil
}

type stderrTail struct{ c *Conn }

func (s stderrTail) Write(p []byte) (int, error) {
	s.c.stderrMu.Lock()
	s.c.stderrBuf = append(s.c.stderrBuf, p...)
	if len(s.c.stderrBuf) > 8192 {
		s.c.stderrBuf = s.c.stderrBuf[len(s.c.stderrBuf)-8192:]
	}
	s.c.stderrMu.Unlock()
	return len(p), nil
}

func (c *Conn) read(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var f frame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			c.fail(&Error{Kind: "invalidFrame", Message: "invalid MSP frame: " + err.Error()})
			continue
		}
		c.receive(f)
	}
	err := c.cmd.Wait()
	c.stderrMu.Lock()
	tail := strings.TrimSpace(string(c.stderrBuf))
	c.stderrMu.Unlock()
	c.fail(classifyExit(c.cmd.ProcessState, err, tail))
	close(c.notify)
	close(c.exited)
}

// classifyExit names a host exit by the exit codes `muse serve` documents.
func classifyExit(state *os.ProcessState, err error, stderr string) *Error {
	kinds := map[int]string{0: "cleanExit", 2: "usage", 3: "credentials", 4: "leaseHeld", 5: "surfaceOff"}
	kind := "crash"
	code := "signal"
	if state != nil && state.Exited() {
		code = strconv.Itoa(state.ExitCode())
		if k, ok := kinds[state.ExitCode()]; ok {
			kind = k
		}
	} else if err != nil {
		code = err.Error()
	}
	msg := "Muse host exited (" + code + ")."
	if stderr != "" {
		msg += " " + stderr
	}
	return &Error{Kind: kind, Message: msg}
}

func (c *Conn) receive(f frame) {
	if f.Method != "" {
		if len(f.ID) > 0 && string(f.ID) != "null" {
			// Muse delivers approvals and questions as notifications; its request forms only need an acknowledgement.
			if f.Method == "approval/request" || f.Method == "userInput/request" {
				_ = c.write(map[string]any{"jsonrpc": "2.0", "id": f.ID, "result": map[string]any{}})
			} else {
				_ = c.write(map[string]any{"jsonrpc": "2.0", "id": f.ID, "error": map[string]any{"code": -32601, "message": "Unsupported server request"}})
			}
			return
		}
		select {
		case c.notify <- Notification{Method: f.Method, Params: f.Params}:
		case <-time.After(30 * time.Second):
			c.fail(&Error{Kind: "backpressured", Message: "Muse notifications are not being consumed"})
		}
		return
	}
	if len(f.ID) == 0 {
		c.fail(&Error{Kind: "invalidFrame", Message: "MSP response has no id"})
		return
	}
	if string(f.ID) == "null" {
		if f.Error != nil {
			c.fail(responseError(f))
		}
		return
	}
	id, err := strconv.ParseInt(strings.Trim(string(f.ID), `"`), 10, 64)
	if err != nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch != nil {
		ch <- f
	}
}

func responseError(f frame) *Error {
	e := &Error{Kind: "rpc", Message: f.Error.Message}
	if f.Error.Data != nil {
		if f.Error.Data.Kind != "" {
			e.Kind = f.Error.Data.Kind
		}
		e.Reason = f.Error.Data.Reason
	}
	if f.Error.Code == -32020 {
		e.Kind = "sessionNotFound"
	}
	return e
}

func (c *Conn) fail(err *Error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return
	}
	c.failure = err
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
}

func (c *Conn) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

// Notifications delivers server notifications in order; it closes when the host exits.
func (c *Conn) Notifications() <-chan Notification { return c.notify }

// Exited closes when the host process has exited.
func (c *Conn) Exited() <-chan struct{} { return c.exited }

// Err is why the host failed, nil while it runs.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure == nil {
		return nil
	}
	return c.failure
}

// Initialize performs the MSP handshake. A fingerprint other than Fingerprint is tolerated, as Paseo does.
func (c *Conn) Initialize(ctx context.Context, timeout time.Duration) (string, error) {
	var res struct {
		Schema struct {
			Fingerprint string `json:"fingerprint"`
		} `json:"schema"`
	}
	params := map[string]any{
		"clientInfo": map[string]any{"name": "kaji", "version": "1"},
		"capabilities": map[string]any{
			"experimentalApi":       true,
			"requestedCapabilities": []string{"sessionMcp", "sessionListStream"},
		},
	}
	if err := c.request(ctx, "initialize", params, &res, timeout); err != nil {
		return "", err
	}
	if err := c.write(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}}); err != nil {
		return "", err
	}
	return res.Schema.Fingerprint, nil
}

// Request sends one request and decodes its result into out (which may be nil).
func (c *Conn) Request(ctx context.Context, method string, params any, out any) error {
	return c.request(ctx, method, params, out, c.timeout)
}

// Command sends an idempotent command: it carries a commandId (generated unless params has one) and retries twice when the host is overloaded or backpressured.
func (c *Conn) Command(ctx context.Context, method string, params map[string]any, out any) error {
	if id, _ := params["commandId"].(string); id == "" {
		params["commandId"] = CommandID()
	}
	for attempt := 0; ; attempt++ {
		err := c.Request(ctx, method, params, out)
		if err == nil || attempt == 2 || !(IsKind(err, "overloaded") || IsKind(err, "backpressured")) {
			return err
		}
		select {
		case <-time.After(time.Duration(100*(attempt+1)) * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Conn) request(ctx context.Context, method string, params any, out any, timeout time.Duration) error {
	c.mu.Lock()
	if c.failure != nil {
		err := c.failure
		c.mu.Unlock()
		return err
	}
	if c.closing {
		c.mu.Unlock()
		return &Error{Kind: "closed", Message: "Muse host is closing"}
	}
	c.seq++
	id := c.seq
	ch := make(chan frame, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	if params == nil {
		params = map[string]any{}
	}
	if err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return &Error{Kind: "closed", Message: err.Error()}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case f, ok := <-ch:
		if !ok {
			if err := c.Err(); err != nil {
				return err
			}
			return &Error{Kind: "closed", Message: "Muse host closed"}
		}
		if f.Error != nil {
			return responseError(f)
		}
		if out != nil && len(f.Result) > 0 {
			if err := json.Unmarshal(f.Result, out); err != nil {
				return &Error{Kind: "invalidFrame", Message: fmt.Sprintf("Muse %s result: %v", method, err)}
			}
		}
		return nil
	case <-timer.C:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return &Error{Kind: "timeout", Message: "Muse " + method + " timed out"}
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Close ends stdin, waits a second for the host to drain, then kills it and waits up to five seconds more.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		<-c.exited
		return nil
	}
	c.closing = true
	c.mu.Unlock()
	_ = c.stdin.Close()
	select {
	case <-c.exited:
		return nil
	case <-time.After(time.Second):
	}
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	select {
	case <-c.exited:
		return nil
	case <-time.After(5 * time.Second):
		return &Error{Kind: "timeout", Message: "Muse host did not close after termination"}
	}
}

// CommandID returns a UUIDv7 command id, the idempotency handle MSP commands carry.
func CommandID() string {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return id.String()
}
