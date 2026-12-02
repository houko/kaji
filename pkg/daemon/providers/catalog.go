//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// ProviderCatalog is what a provider reports about itself at runtime: its models, modes, option controls and the slash commands seen while probing.
type ProviderCatalog struct {
	Models   []protocol.AgentModelDefinition
	Modes    []protocol.AgentMode
	Controls []protocol.AgentOptionControl
	Commands []protocol.SlashCommand
}

// CatalogProvider discovers models and modes from the provider itself (Codex model/list, OpenCode /config/providers, ACP session/new, Pi get_available_models, Claude settings.json).
type CatalogProvider interface {
	FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error)
}

// CommandLister lists provider-native slash commands and skills for a working directory.
type CommandLister interface {
	ListCommands(ctx context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error)
}

// SessionInfo carries provider-reported session changes such as an agent-initiated mode switch or a generated title.
type SessionInfo struct {
	ModeID string
	Title  string
}

// SessionInfoSink is optionally implemented by an EventSink to receive SessionInfo updates.
type SessionInfoSink interface {
	OnSessionInfo(info SessionInfo)
}

func reportSessionInfo(sink EventSink, info SessionInfo) {
	if s, ok := sink.(SessionInfoSink); ok {
		s.OnSessionInfo(info)
	}
}

// probeEnv keeps catalog probes from opening a browser for an auth flow; Gemini CLI honors NO_BROWSER.
var probeEnv = map[string]string{"NO_BROWSER": "true"}

// stdioRPC is a minimal JSON-RPC 2.0 client over a child process's stdin/stdout, used by short-lived catalog probes.
type stdioRPC struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	writeMu  sync.Mutex
	nextID   atomic.Int64
	mu       sync.Mutex
	pending  map[string]chan rpcEnvelope
	onNotify func(method string, params json.RawMessage)
	done     chan struct{}
	stderr   strings.Builder
}

func startStdioRPC(ctx context.Context, bin string, args []string, dir string, env []string, onNotify func(string, json.RawMessage)) (*stdioRPC, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	isolateProcessGroup(cmd)
	cmd.Cancel = func() error {
		killProcessGroup(cmd)
		return nil
	}
	c := &stdioRPC{cmd: cmd, pending: make(map[string]chan rpcEnvelope), onNotify: onNotify, done: make(chan struct{})}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = &lockedWriter{w: &c.stderr, mu: &c.mu}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c.stdin = stdin
	go c.read(stdout)
	return c, nil
}

type lockedWriter struct {
	w  *strings.Builder
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.w.Len() < 64*1024 {
		l.w.Write(p)
	}
	return len(p), nil
}

func (c *stdioRPC) read(stdout io.Reader) {
	defer close(c.done)
	defer func() {
		c.mu.Lock()
		for k, ch := range c.pending {
			close(ch)
			delete(c.pending, k)
		}
		c.mu.Unlock()
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg rpcEnvelope
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method == "" && len(msg.ID) > 0 {
			key := strings.Trim(string(msg.ID), `"`)
			c.mu.Lock()
			ch := c.pending[key]
			c.mu.Unlock()
			if ch != nil {
				ch <- msg
			}
			continue
		}
		if msg.Method != "" && len(msg.ID) > 0 && string(msg.ID) != "null" {
			// Probes never serve client requests (permissions, fs, terminals).
			_ = c.send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "method not supported during catalog probe: " + msg.Method}})
			continue
		}
		if msg.Method != "" && c.onNotify != nil {
			c.onNotify(msg.Method, msg.Params)
		}
	}
}

func (c *stdioRPC) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

// Call sends a request and waits for its response.
func (c *stdioRPC) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	key := fmt.Sprintf("%d", id)
	ch := make(chan rpcEnvelope, 1)
	c.mu.Lock()
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	if err := c.send(payload); err != nil {
		return nil, err
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, c.exitError(method)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, resp.Error.Message)
		}
		return resp.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Notify sends a notification without waiting.
func (c *stdioRPC) Notify(method string, params any) {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		payload["params"] = params
	}
	_ = c.send(payload)
}

func (c *stdioRPC) exitError(method string) error {
	c.mu.Lock()
	msg := strings.TrimSpace(c.stderr.String())
	c.mu.Unlock()
	if msg != "" {
		lines := strings.Split(msg, "\n")
		return fmt.Errorf("%s: process exited: %s", method, strings.TrimSpace(lines[len(lines)-1]))
	}
	return fmt.Errorf("%s: process exited", method)
}

// Close ends the process: stdin is closed first so well-behaved servers exit, then the process is killed.
func (c *stdioRPC) Close() {
	_ = c.stdin.Close()
	select {
	case <-c.done:
	case <-time.After(500 * time.Millisecond):
	}
	killProcessGroup(c.cmd)
	_ = c.cmd.Wait()
}

func probeDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return ""
}

var errNotInstalled = errors.New("provider CLI not found on PATH")
