//go:build !js

// Package msp speaks the Muse Session Protocol: line-delimited JSON-RPC 2.0 frames over the stdio of `muse serve`. Ported from Paseo plugins/muse-provider/server/connection.ts and wire.ts.
package msp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/sourcegraph/jsonrpc2"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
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

// Options configure how `muse serve` is started.
type Options struct {
	// Binary is the muse executable.
	Binary string
	// Args come before the `serve` subcommand.
	Args []string
	// ServeArgs follow the `serve` subcommand.
	ServeArgs []string
	Cwd       string
	// Env is added to the daemon's environment.
	Env map[string]string
	// Prepare, when set, changes the command before it starts.
	Prepare func(*exec.Cmd)
	// Timeout bounds each request; zero means 10 seconds.
	Timeout time.Duration
}

// Conn is one running `muse serve` host.
type Conn struct {
	cmd     *exec.Cmd
	rpc     *stdiorpc.Conn
	timeout time.Duration

	mu         sync.Mutex
	failure    error
	failCtx    context.Context
	failCancel context.CancelFunc
	closing    bool

	notify    chan Notification
	exited    chan struct{}
	stderrMu  sync.Mutex
	stderrRaw []byte
	stderrBuf []byte
}

// Start launches `muse serve` and begins reading frames. Call Initialize before any other request.
func Start(opts Options) (*Conn, error) {
	args := slices.Concat(opts.Args, []string{"serve"}, opts.ServeArgs)
	cmd := exec.Command(opts.Binary, args...)
	cmd.Dir = opts.Cwd
	cmd.Env = os.Environ()
	for k, v := range opts.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if opts.Prepare != nil {
		opts.Prepare(cmd)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	failCtx, failCancel := context.WithCancel(context.Background())
	c := &Conn{
		cmd:        cmd,
		timeout:    opts.Timeout,
		failCtx:    failCtx,
		failCancel: failCancel,
		notify:     make(chan Notification, 256),
		exited:     make(chan struct{}),
	}
	if c.timeout == 0 {
		c.timeout = 10 * time.Second
	}
	cmd.Stderr = stderrTail{c}
	if err := cmd.Start(); err != nil {
		return nil, &Error{Kind: "spawn", Message: err.Error()}
	}
	c.rpc = stdiorpc.New(stdin, stdout, stdiorpc.Options{
		Name:   "muse",
		Handle: c.receive,
		OnInvalidLine: func(_ []byte, err error) {
			c.fail(&Error{Kind: "invalidFrame", Message: "invalid MSP frame: " + err.Error()})
		},
		OnUnmatchedResponse: func(resp *jsonrpc2.Response) {
			// Requests carry ids from 1, so the zero id is the null id Muse puts on an error that answers no request.
			if resp.ID == (jsonrpc2.ID{}) && resp.Error != nil {
				var data json.RawMessage
				if resp.Error.Data != nil {
					data = *resp.Error.Data
				}
				c.fail(responseError(resp.Error.Code, resp.Error.Message, data))
			}
		},
	})
	go c.wait()
	return c, nil
}

type stderrTail struct{ c *Conn }

func (s stderrTail) Write(p []byte) (int, error) {
	s.c.stderrMu.Lock()
	const maxStderr = 8192
	const compactLimit = maxStderr * 2
	if len(p) >= maxStderr {
		if cap(s.c.stderrRaw) < compactLimit {
			s.c.stderrRaw = make([]byte, maxStderr, compactLimit)
		} else {
			s.c.stderrRaw = s.c.stderrRaw[:maxStderr]
		}
		copy(s.c.stderrRaw, p[len(p)-maxStderr:])
		s.c.stderrBuf = s.c.stderrRaw
	} else {
		if cap(s.c.stderrRaw) < compactLimit {
			raw := make([]byte, len(s.c.stderrBuf), compactLimit)
			copy(raw, s.c.stderrBuf)
			s.c.stderrRaw = raw
		}
		if len(s.c.stderrRaw)+len(p) > compactLimit {
			// Compact once per maxStderr bytes written instead of shifting on every Write.
			tail := s.c.stderrRaw[len(s.c.stderrRaw)-maxStderr:]
			copy(s.c.stderrRaw[:maxStderr], tail)
			s.c.stderrRaw = s.c.stderrRaw[:maxStderr]
		}
		s.c.stderrRaw = append(s.c.stderrRaw, p...)
		if len(s.c.stderrRaw) > maxStderr {
			s.c.stderrBuf = s.c.stderrRaw[len(s.c.stderrRaw)-maxStderr:]
		} else {
			s.c.stderrBuf = s.c.stderrRaw
		}
	}
	s.c.stderrMu.Unlock()
	return len(p), nil
}

// wait reaps the host once its output has ended (killing it first when reading failed, since it would block on a full pipe) and records why it exited.
func (c *Conn) wait() {
	<-c.rpc.Drained()
	readErr := c.rpc.Err()
	if readErr != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	err := c.cmd.Wait()
	c.stderrMu.Lock()
	tail := strings.TrimSpace(string(c.stderrBuf))
	c.stderrMu.Unlock()
	exit := classifyExit(c.cmd.ProcessState, err, tail)
	if readErr != nil {
		exit.Message += " " + readErr.Error()
	}
	c.fail(exit)
	close(c.notify)
	close(c.exited)
}

// classifyExit names a host exit by the exit codes `muse serve` documents.
func classifyExit(state *os.ProcessState, err error, stderr string) *Error {
	kind := "crash"
	code := "signal"
	if state != nil && state.Exited() {
		ec := state.ExitCode()
		code = strconv.Itoa(ec)
		switch ec {
		case 0:
			kind = "cleanExit"
		case 2:
			kind = "usage"
		case 3:
			kind = "credentials"
		case 4:
			kind = "leaseHeld"
		case 5:
			kind = "surfaceOff"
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

// receive handles a server request or notification on the read goroutine, so notifications keep their order.
func (c *Conn) receive(r *stdiorpc.Request) {
	if !r.Notif {
		// Muse delivers approvals and questions as notifications; its request forms only need an acknowledgement.
		if r.Method == "approval/request" || r.Method == "userInput/request" {
			_ = r.Reply(map[string]any{}, nil)
		} else {
			_ = r.Reply(nil, stdiorpc.MethodNotFound("Unsupported server request"))
		}
		return
	}
	notif := Notification{Method: r.Method, Params: r.Params}
	select {
	case c.notify <- notif:
		return
	default:
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case c.notify <- notif:
	case <-timer.C:
		c.fail(&Error{Kind: "backpressured", Message: "Muse notifications are not being consumed"})
	}
}

// responseError classifies an MSP error response by the kind and reason in its data.
func responseError(code int64, message string, data json.RawMessage) *Error {
	e := &Error{Kind: "rpc", Message: message}
	var d struct {
		Kind   string `json:"kind"`
		Reason string `json:"reason"`
	}
	if len(data) > 0 && json.Unmarshal(data, &d) == nil {
		if d.Kind != "" {
			e.Kind = d.Kind
		}
		e.Reason = d.Reason
	}
	if code == -32020 {
		e.Kind = "sessionNotFound"
	}
	return e
}

// fail records the first failure and ends every pending request with it.
func (c *Conn) fail(err *Error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return
	}
	c.failure = err
	if c.failCancel != nil {
		c.failCancel()
	}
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
	if err := c.rpc.Notify("initialized", map[string]any{}); err != nil {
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
	c.mu.Unlock()
	if params == nil {
		params = map[string]any{}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if c.failCtx != nil {
		stop := context.AfterFunc(c.failCtx, cancel)
		defer stop()
	}
	raw, err := c.rpc.Call(callCtx, method, params)
	if err == nil {
		if out != nil && len(raw) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return &Error{Kind: "invalidFrame", Message: fmt.Sprintf("Muse %s result: %v", method, err)}
			}
		}
		return nil
	}
	var rpcErr *stdiorpc.Error
	switch {
	case errors.As(err, &rpcErr):
		return responseError(rpcErr.Code, rpcErr.Message, rpcErr.Data)
	case errors.Is(err, io.EOF) || c.rpc.Err() != nil:
		// The host's output ended; how it exited is known once it has been reaped.
		select {
		case <-c.exited:
		case <-callCtx.Done():
		}
	}
	if failure := c.Err(); failure != nil {
		return failure
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: "timeout", Message: "Muse " + method + " timed out"}
	}
	if errors.Is(err, io.EOF) {
		return &Error{Kind: "closed", Message: "Muse host closed"}
	}
	return &Error{Kind: "closed", Message: err.Error()}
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
	_ = c.rpc.Close()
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
