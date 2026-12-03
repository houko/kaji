//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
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
	Profiles  *profiles.Manager
	Workflows *workflows.Engine
	Browser   BrowserTools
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
	SetWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error)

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
	// NotifyScheduleRun flags the agent's running scheduled run as alerted and raises attention with message.
	NotifyScheduleRun(agentID, message string) (protocol.ScheduleRun, error)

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
	// deferred holds the tools a deferred-mode policy withholds until tool_search loads their group (see tool_search.go).
	deferred []deferredTool
	mu       sync.Mutex
	loaded   map[string]bool
}

func (c *catalog) allows(group, name string) bool {
	return c.cfg.KajiToolGroupEnabled(group) && c.policy.ToolEnabled(name)
}

func addTool[In any](c *catalog, group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) {
	if !c.allows(group, t.Name) {
		return
	}
	if c.defers(group) {
		c.deferred = append(c.deferred, deferTool(group, t, h))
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

// ToolNames lists the tools a session of callerID lists at start; deferred groups are left out.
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
		loaded: make(map[string]bool),
	}
	if callerID != "" {
		if snap, ok := s.agents.Get(callerID); ok {
			c.policy = c.cfg.KajiToolsPolicyFor(snap.Provider)
		}
	}
	s.registerAgentTools(c)
	s.registerLeadTools(c)
	registerRemoteHostTools(c, s.remote)
	s.registerWorkspaceTools(c)
	s.registerTerminalTools(c)
	s.registerProviderTools(c)
	s.registerScheduleTools(c)
	registerBrowserTools(c, s.agents, s.deps.Browser)
	if s.deps.ChangeRequests != nil {
		registerChangeRequestTools(c, s.deps.ChangeRequests)
	}
	registerToolSearch(c)
	return c.srv, c.names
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
