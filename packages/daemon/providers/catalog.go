//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProviderCatalog is what a provider reports about itself at runtime: its models, modes, option controls and the slash commands seen while probing.
type ProviderCatalog struct {
	Models   []protocol.AgentModelDefinition
	Modes    []protocol.SessionMode
	Controls []protocol.AgentOptionControl
	Commands []protocol.SlashCommand
	// ModelsComplete says that a session ignores or refuses every model that is not in Models.
	ModelsComplete bool
}

// CatalogProvider discovers models and modes from the provider itself (Codex model/list, OpenCode /config/providers, ACP session/new, Pi get_available_models, Claude settings.json).
type CatalogProvider interface {
	FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error)
}

// ProjectCatalogProvider is a CatalogProvider whose models and modes depend on the directory of the session, because the configuration of a project can add its own. FetchCatalog reports those outside any project.
type ProjectCatalogProvider interface {
	CatalogProvider
	FetchCatalogIn(ctx context.Context, launch LaunchOverride, dir string) (ProviderCatalog, error)
}

// ModelDescriber describes a model its catalog does not list, for one that a profile or the default model names in full.
type ModelDescriber interface {
	DescribeModel(id string) (protocol.AgentModelDefinition, bool)
}

// CommandLister lists provider-native slash commands and skills for a working directory.
type CommandLister interface {
	ListCommands(ctx context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error)
}

// SubagentLister lists the subagents a message can call in a working directory.
type SubagentLister interface {
	ListSubagentDefinitions(ctx context.Context, cwd string, launch LaunchOverride) ([]protocol.SubagentDefinition, error)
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

// CommandsSink is optionally implemented by an EventSink to receive the slash commands an agent advertises during a turn.
type CommandsSink interface {
	OnCommands(cmds []protocol.SlashCommand)
}

// CommandsKeeper is implemented by providers that list the commands their last session advertised, for a session that ran in a worker process.
type CommandsKeeper interface {
	SetCommands(cmds []protocol.SlashCommand)
}

func reportSessionInfo(sink EventSink, info SessionInfo) {
	if s, ok := sink.(SessionInfoSink); ok {
		s.OnSessionInfo(info)
	}
}

// probeEnv keeps catalog probes from opening a browser for an auth flow; Gemini CLI honors NO_BROWSER.
var probeEnv = map[string]string{"NO_BROWSER": "true"}

// stdioRPC is a JSON-RPC 2.0 client over a child process's stdin/stdout, used by short-lived catalog probes.
type stdioRPC struct {
	cmd    *exec.Cmd
	conn   *stdiorpc.Conn
	mu     sync.Mutex
	stderr strings.Builder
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
	c := &stdioRPC{cmd: cmd}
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
	c.conn = stdiorpc.New(stdin, stdout, stdiorpc.Options{Handle: func(r *stdiorpc.Request) {
		if !r.Notif {
			// Probes never serve client requests (permissions, fs, terminals).
			_ = r.Reply(nil, stdiorpc.MethodNotFound("method not supported during catalog probe: "+r.Method))
			return
		}
		if onNotify != nil {
			onNotify(r.Method, r.Params)
		}
	}})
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

// Call sends a request and waits for its response.
func (c *stdioRPC) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := c.conn.Call(ctx, method, params)
	if errors.Is(err, io.EOF) {
		return nil, c.exitError(method)
	}
	return raw, err
}

// Notify sends a notification without waiting.
func (c *stdioRPC) Notify(method string, params any) {
	_ = c.conn.Notify(method, params)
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
	_ = c.conn.Close()
	select {
	case <-c.conn.Drained():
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
