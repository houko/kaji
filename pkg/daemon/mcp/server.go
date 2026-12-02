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
	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/daemon/profiles"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/daemon/workflows"
	"github.com/yldm/kaji/pkg/protocol"
)

// ExtendedDeps wires optional daemon subsystems (profiles, workflows, browser automation) into MCP tools.
type ExtendedDeps struct {
	Profiles    *profiles.Manager
	Workflows   *workflows.Engine
	ExecBrowser func(ctx context.Context, cmd protocol.BrowserCommand) (protocol.BrowserCommandResult, error)
}

// Server exposes Kaji's built-in agent-to-agent orchestration & browser automation tools over MCP Streamable HTTP.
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

type browserClickInput struct {
	X float64 `json:"x" jsonschema:"X coordinate in points"`
	Y float64 `json:"y" jsonschema:"Y coordinate in points"`
}

type browserTypeInput struct {
	Text string `json:"text" jsonschema:"Text to type into the focused element in the embedded browser pane"`
}

// NewServer registers Kaji's orchestration & browser automation tool catalog on an MCP server.
func NewServer(st *store.Store, am *agent.Manager, gitSvc *git.Service, ext ...ExtendedDeps) *Server {
	var deps ExtendedDeps
	if len(ext) > 0 {
		deps = ext[0]
	}
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "kaji-orchestration",
		Version: "0.1.0",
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

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "git_status",
		Description: "Inspect git branch, dirty state, and diff summary for a workspace directory",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in gitStatusInput) (*sdkmcp.CallToolResult, any, error) {
		st := gitSvc.Status(ctx, in.Cwd, "")
		return jsonTextResult(st), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "search_chats",
		Description: "Full-text search across agent conversation timelines",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in searchChatsInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := am.SearchTimeline(protocol.SearchAgentsRequest{
			Query:       in.Query,
			WorkspaceID: in.WorkspaceID,
			Limit:       in.Limit,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_profiles",
		Description: "List configured agent profiles (provider, model, mode, system prompt)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ listProfilesInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.Profiles == nil {
			return jsonTextResult([]protocol.AgentProfile{}), nil, nil
		}
		list, err := deps.Profiles.ListProfiles()
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "run_workflow",
		Description: "Execute a saved YAML workflow by ID",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in runWorkflowInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.Workflows == nil {
			return nil, nil, errors.New("workflows engine unavailable")
		}
		run, err := deps.Workflows.Run(in.WorkflowID, in.Cwd, in.Variables)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(run), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate the active Kaji embedded WebView browser pane to a URL",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserNavigateInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.ExecBrowser == nil {
			return nil, nil, errors.New("browser bridge unavailable")
		}
		res, err := deps.ExecBrowser(ctx, protocol.BrowserCommand{Action: "navigate", URL: in.URL})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "browser_evaluate",
		Description: "Evaluate a JavaScript expression inside the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserEvaluateInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.ExecBrowser == nil {
			return nil, nil, errors.New("browser bridge unavailable")
		}
		res, err := deps.ExecBrowser(ctx, protocol.BrowserCommand{Action: "evaluate", Script: in.Script})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "browser_click",
		Description: "Send a pointer click at (x, y) to the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserClickInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.ExecBrowser == nil {
			return nil, nil, errors.New("browser bridge unavailable")
		}
		res, err := deps.ExecBrowser(ctx, protocol.BrowserCommand{Action: "click", X: in.X, Y: in.Y})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "browser_type",
		Description: "Type text into the focused element inside the active Kaji embedded WebView browser pane",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in browserTypeInput) (*sdkmcp.CallToolResult, any, error) {
		if deps.ExecBrowser == nil {
			return nil, nil, errors.New("browser bridge unavailable")
		}
		res, err := deps.ExecBrowser(ctx, protocol.BrowserCommand{Action: "type", Text: in.Text})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return srv
	}, nil)
	return &Server{mcpServer: srv, handler: handler, remote: remote}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func jsonTextResult(v any) *sdkmcp.CallToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(b)},
		},
	}
}
