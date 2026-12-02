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
	"github.com/yldm/kaji/pkg/daemon/schedule"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/daemon/workflows"
	"github.com/yldm/kaji/pkg/protocol"
)

// ExtendedDeps wires optional daemon subsystems (profiles, workflows, browser automation, workspaces, terminals, scripts, schedules, providers) into MCP tools.
type ExtendedDeps struct {
	Profiles    *profiles.Manager
	Workflows   *workflows.Engine
	ExecBrowser func(ctx context.Context, cmd protocol.BrowserCommand) (protocol.BrowserCommandResult, error)
	Schedules   *schedule.Runner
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
	mcpServer *sdkmcp.Server
	handler   http.Handler
	remote    *remoteHostsRef
}

type listWorkspacesInput struct {
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived workspaces"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type listAgentsInput struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID filter"`
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived agents"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type createAgentInput struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"Target workspace ID"`
	Cwd         string `json:"cwd" jsonschema:"Working directory for the new agent"`
	Provider    string `json:"provider,omitempty" jsonschema:"Provider ID (claude, codex, opencode, cursor, kimi, pi, omp, gemini, demo)"`
	Model       string `json:"model,omitempty" jsonschema:"Optional model ID"`
	Prompt      string `json:"prompt" jsonschema:"Initial task prompt for the agent"`
	ServerID    string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); remote creation needs workspace_id and provider"`
}

type sendMessageInput struct {
	AgentID  string `json:"agent_id" jsonschema:"Target agent ID"`
	Text     string `json:"text" jsonschema:"Follow-up message text"`
	ServerID string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type waitAgentInput struct {
	AgentID   string `json:"agent_id" jsonschema:"Agent ID to wait for"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 30000)"`
	ServerID  string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type stopAgentInput struct {
	AgentID  string `json:"agent_id" jsonschema:"Agent ID to abort"`
	ServerID string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type gitStatusInput struct {
	Cwd string `json:"cwd" jsonschema:"Workspace directory path"`
}

type searchChatsInput struct {
	Query       string `json:"query" jsonschema:"Search query across agent timelines"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID filter"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max results (default 30)"`
}

type listProfilesInput struct{}

type runWorkflowInput struct {
	WorkflowID string            `json:"workflow_id" jsonschema:"Workflow ID to execute"`
	Cwd        string            `json:"cwd,omitempty" jsonschema:"Optional working directory override"`
	Variables  map[string]string `json:"variables,omitempty" jsonschema:"Optional workflow input variables"`
}

type browserNavigateInput struct {
	URL string `json:"url" jsonschema:"URL to navigate the embedded browser pane to"`
}

type browserEvaluateInput struct {
	Script string `json:"script" jsonschema:"JavaScript expression to evaluate in the embedded browser pane"`
}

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
	s := &Server{st: st, agents: am, git: gitSvc}
	if len(ext) > 0 {
		s.deps = ext[0]
	}
	s.handler = sdkmcp.NewStreamableHTTPHandler(func(r *http.Request) *sdkmcp.Server {
		return s.SessionServer(CallerFrom(r.Context()))
	}, nil)
	remote := &remoteHostsRef{}
	registerRemoteHostTools(srv, remote)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_workspaces",
		Description: "List workspaces managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listWorkspacesInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := remote.forward(ctx, in.ServerID, protocol.MsgFetchWorkspacesReq, map[string]any{"includeArchived": in.IncludeArchived}); ok {
			return res, nil, err
		}
		list, err := st.ListWorkspaces(in.IncludeArchived)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_agents",
		Description: "List coding agents managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listAgentsInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := remote.forward(ctx, in.ServerID, protocol.MsgFetchAgentsReq, map[string]any{"workspaceId": in.WorkspaceID, "includeArchived": in.IncludeArchived}); ok {
			return res, nil, err
		}
		list := am.List(in.WorkspaceID, in.IncludeArchived)
		return jsonTextResult(list), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "create_agent",
		Description: "Spawn a new coding agent in a workspace with an initial prompt",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createAgentInput) (*sdkmcp.CallToolResult, any, error) {
		createReq := protocol.CreateAgentRequest{
			WorkspaceID: in.WorkspaceID,
			Cwd:         in.Cwd,
			Config: protocol.AgentConfig{
				Provider: in.Provider,
				Model:    in.Model,
			},
			Prompt: in.Prompt,
		}
		if !remote.isLocal(in.ServerID) && (in.WorkspaceID == "" || in.Provider == "") {
			return nil, nil, errors.New("remote agent creation needs workspace_id and provider on the destination host")
		}
		if res, ok, err := remote.forward(ctx, in.ServerID, protocol.MsgCreateAgentReq, createReq); ok {
			return res, nil, err
		}
		ag, err := am.Create(createReq)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ag), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "send_agent_message",
		Description: "Send a follow-up task message to an existing coding agent",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendMessageInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := remote.forward(ctx, in.ServerID, protocol.MsgSendAgentMsgReq, protocol.SendAgentMessageRequest{AgentID: in.AgentID, Text: in.Text}); ok {
			return res, nil, err
		}
		ag, err := am.SendMessage(protocol.SendAgentMessageRequest{
			AgentID: in.AgentID,
			Text:    in.Text,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ag), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "wait_for_agent",
		Description: "Wait for a running coding agent to finish its current turn and return its last message",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in waitAgentInput) (*sdkmcp.CallToolResult, any, error) {
		timeout := 30 * time.Second
		if in.TimeoutMs > 0 {
			timeout = time.Duration(in.TimeoutMs) * time.Millisecond
		}
		if !remote.isLocal(in.ServerID) {
			wctx, cancel := context.WithTimeout(ctx, timeout+10*time.Second)
			defer cancel()
			if res, ok, err := remote.forward(wctx, in.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{AgentID: in.AgentID, TimeoutMs: int(timeout / time.Millisecond)}); ok {
				return res, nil, err
			}
		}
		wctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err := am.WaitForFinish(wctx, in.AgentID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "stop_agent",
		Description: "Abort the currently running turn of a coding agent",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in stopAgentInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := remote.forward(ctx, in.ServerID, protocol.MsgAbortAgentReq, map[string]string{"agentId": in.AgentID}); ok {
			return res, nil, err
		}
		if err := am.Abort(in.AgentID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"aborted": true, "agentId": in.AgentID}), nil, nil
	})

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
	s.registerWorkspaceTools(c)
	s.registerTerminalTools(c)
	s.registerProviderTools(c)
	s.registerScheduleTools(c)
	s.registerBrowserTools(c)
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

	if deps.ChangeRequests != nil {
		registerChangeRequestTools(srv, deps.ChangeRequests)
	}

	if deps.Schedules != nil {
		registerScheduleTools(srv, deps.Schedules)
	}

	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return srv
	}, nil)
	return &Server{mcpServer: srv, handler: handler, remote: remote}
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
