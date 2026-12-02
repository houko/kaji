//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/daemon/agent"
	"github.com/yldm/kaji/pkg/daemon/agent/prwatch"
	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/daemon/profiles"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/daemon/workflows"
	"github.com/yldm/kaji/pkg/protocol"
)

// ExtendedDeps wires optional daemon subsystems (profiles, workflows, browser automation, workspaces, terminals, scripts, schedules, providers) into MCP tools.
type ExtendedDeps struct {
	Profiles    *profiles.Manager
	Workflows   *workflows.Engine
	ExecBrowser func(ctx context.Context, cmd protocol.BrowserCommand) (protocol.BrowserCommandResult, error)
	// Ops runs workspace, terminal, script, schedule and provider operations; nil leaves those tools out.
	Ops DaemonOps
	// Config returns the live daemon config used for tool group and per-provider tool policies; nil enables every tool.
	Config func() protocol.DaemonConfig
	// ChangeRequests backs the subscribe_change_request / unsubscribe_change_request tools.
	ChangeRequests *prwatch.Watches
}

// DaemonOps is the daemon-level surface the agent tools need beyond the agent manager.
type DaemonOps interface {
	CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error)
	RenameWorkspace(workspaceID, title string) (protocol.Workspace, error)
	ArchiveWorkspace(ctx context.Context, workspaceID string, removeWorktree bool) (protocol.Workspace, error)

	ListTerminals(workspaceID string) []protocol.TerminalInfo
	CreateTerminal(req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error)
	KillTerminal(terminalID string) error
	CaptureTerminal(terminalID string) (string, error)
	WriteTerminal(terminalID string, data []byte) error

	ListScripts(workspaceID, cwd string) []protocol.ScriptStatus
	StartScript(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error)
	StopScript(workspaceID, scriptID string) error

	ListSchedules() ([]protocol.Schedule, error)
	CreateSchedule(sc protocol.Schedule) (protocol.Schedule, error)
	UpdateSchedule(sc protocol.Schedule) (protocol.Schedule, error)
	DeleteSchedule(id string) error
	ScheduleLogs(id string, limit int) ([]protocol.ScheduleRun, error)
	RunScheduleOnce(id string) (protocol.ScheduleRun, error)

	ProviderSnapshots(ctx context.Context) []protocol.ProviderSnapshotEntry
}

// Server exposes Kaji's agent-to-agent orchestration, workspace, terminal, schedule and browser tools over MCP Streamable HTTP. Each MCP session gets its own tool catalog bound to the calling agent (if any), so tool policies and caller identity are fixed at session start.
type Server struct {
	st      *store.Store
	agents  *agent.Manager
	git     *git.Service
	deps    ExtendedDeps
	handler http.Handler
	remote  *remoteHostsRef
}

type callerKey struct{}

// WithCaller attaches an authenticated calling agent ID to a request context.
func WithCaller(ctx context.Context, agentID string) context.Context {
	return context.WithValue(ctx, callerKey{}, agentID)
}

// CallerFrom returns the authenticated calling agent ID, or "" for an external MCP client.
func CallerFrom(ctx context.Context) string {
	id, _ := ctx.Value(callerKey{}).(string)
	return id
}

// NewServer builds the agent MCP endpoint.
func NewServer(st *store.Store, am *agent.Manager, gitSvc *git.Service, ext ...ExtendedDeps) *Server {
	s := &Server{st: st, agents: am, git: gitSvc, remote: &remoteHostsRef{}}
	if len(ext) > 0 {
		s.deps = ext[0]
	}
	s.handler = sdkmcp.NewStreamableHTTPHandler(func(r *http.Request) *sdkmcp.Server {
		return s.SessionServer(CallerFrom(r.Context()))
	}, nil)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) config() protocol.DaemonConfig {
	if s.deps.Config == nil {
		return protocol.DaemonConfig{}
	}
	return s.deps.Config()
}

// catalog registers tools for one MCP session after applying the tool group and provider policies.
type catalog struct {
	srv    *sdkmcp.Server
	caller string
	cfg    protocol.DaemonConfig
	policy *protocol.KajiToolsPolicy
	names  []string
}

func (c *catalog) allows(group, name string) bool {
	return c.cfg.KajiToolGroupEnabled(group) && c.policy.ToolEnabled(name)
}

func addTool[In any](c *catalog, group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) {
	if !c.allows(group, t.Name) {
		return
	}
	sdkmcp.AddTool(c.srv, t, h)
	c.names = append(c.names, t.Name)
}

// SessionServer builds the MCP server for one session of callerID ("" for an external client).
func (s *Server) SessionServer(callerID string) *sdkmcp.Server {
	srv, _ := s.buildSession(callerID)
	return srv
}

// ToolNames lists the tools a session of callerID receives.
func (s *Server) ToolNames(callerID string) []string {
	_, names := s.buildSession(callerID)
	return names
}

func (s *Server) buildSession(callerID string) (*sdkmcp.Server, []string) {
	c := &catalog{
		srv: sdkmcp.NewServer(&sdkmcp.Implementation{
			Name:    "kaji-orchestration",
			Version: "0.2.0",
		}, nil),
		caller: callerID,
		cfg:    s.config(),
	}
	if callerID != "" {
		if snap, ok := s.agents.Get(callerID); ok {
			c.policy = c.cfg.KajiToolsPolicyFor(snap.Provider)
		}
	}
	s.registerAgentTools(c)
	registerRemoteHostTools(c, s.remote)
	s.registerWorkspaceTools(c)
	s.registerTerminalTools(c)
	s.registerProviderTools(c)
	s.registerScheduleTools(c)
	s.registerBrowserTools(c)
	if s.deps.ChangeRequests != nil {
		registerChangeRequestTools(c, s.deps.ChangeRequests)
	}
	return c.srv, c.names
}

func (s *Server) registerBrowserTools(c *catalog) {
	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate the active Kaji embedded WebView browser pane to a URL",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserNavigateInput) (*sdkmcp.CallToolResult, any, error) {
		return s.browser(ctx, protocol.BrowserCommand{Action: "navigate", URL: in.URL})
	})
	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_evaluate",
		Description: "Evaluate a JavaScript expression inside the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserEvaluateInput) (*sdkmcp.CallToolResult, any, error) {
		return s.browser(ctx, protocol.BrowserCommand{Action: "evaluate", Script: in.Script})
	})
	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_click",
		Description: "Send a pointer click at (x, y) to the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserClickInput) (*sdkmcp.CallToolResult, any, error) {
		return s.browser(ctx, protocol.BrowserCommand{Action: "click", X: in.X, Y: in.Y})
	})
	addTool(c, protocol.KajiToolGroupBrowser, &sdkmcp.Tool{
		Name:        "browser_type",
		Description: "Type text into the focused element inside the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTypeInput) (*sdkmcp.CallToolResult, any, error) {
		return s.browser(ctx, protocol.BrowserCommand{Action: "type", Text: in.Text})
	})
}

func (s *Server) browser(ctx context.Context, cmd protocol.BrowserCommand) (*sdkmcp.CallToolResult, any, error) {
	if s.deps.ExecBrowser == nil {
		return nil, nil, errors.New("browser bridge unavailable")
	}
	res, err := s.deps.ExecBrowser(ctx, cmd)
	if err != nil {
		return nil, nil, err
	}
	return jsonTextResult(res), nil, nil
}

type browserNavigateInput struct {
	URL string `json:"url" jsonschema:"URL to navigate the embedded browser pane to"`
}

type browserEvaluateInput struct {
	Script string `json:"script" jsonschema:"JavaScript expression to evaluate in the embedded browser pane"`
}

type browserClickInput struct {
	X float64 `json:"x" jsonschema:"X coordinate in points"`
	Y float64 `json:"y" jsonschema:"Y coordinate in points"`
}

type browserTypeInput struct {
	Text string `json:"text" jsonschema:"Text to type into the focused element in the embedded browser pane"`
}

func waitTimeout(ms int, def time.Duration) time.Duration {
	if ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return def
}

func jsonTextResult(v any) *sdkmcp.CallToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(b)},
		},
	}
}
