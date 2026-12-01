//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm/kaji/pkg/daemon/agent"
	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// Server exposes Kaji's built-in agent-to-agent orchestration tools over MCP Streamable HTTP.
type Server struct {
	mcpServer *sdkmcp.Server
	handler   http.Handler
}

type listWorkspacesInput struct {
	IncludeArchived bool `json:"include_archived,omitempty" jsonschema:"Include archived workspaces"`
}

type listAgentsInput struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID filter"`
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived agents"`
}

type createAgentInput struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"Target workspace ID"`
	Cwd         string `json:"cwd" jsonschema:"Working directory for the new agent"`
	Provider    string `json:"provider,omitempty" jsonschema:"Provider ID (claude, codex, copilot, opencode, pi, demo)"`
	Model       string `json:"model,omitempty" jsonschema:"Optional model ID"`
	Prompt      string `json:"prompt" jsonschema:"Initial task prompt for the agent"`
}

type sendMessageInput struct {
	AgentID string `json:"agent_id" jsonschema:"Target agent ID"`
	Text    string `json:"text" jsonschema:"Follow-up message text"`
}

type waitAgentInput struct {
	AgentID   string `json:"agent_id" jsonschema:"Agent ID to wait for"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 30000)"`
}

type stopAgentInput struct {
	AgentID string `json:"agent_id" jsonschema:"Agent ID to abort"`
}

type gitStatusInput struct {
	Cwd string `json:"cwd" jsonschema:"Workspace directory path"`
}

// NewServer registers Kaji's orchestration tool catalog on an MCP server.
func NewServer(st *store.Store, am *agent.Manager, gitSvc *git.Service) *Server {
	srv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "kaji-orchestration",
		Version: "0.1.0",
	}, nil)

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "list_workspaces",
		Description: "List workspaces managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listWorkspacesInput) (*sdkmcp.CallToolResult, any, error) {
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
		list := am.List(in.WorkspaceID, in.IncludeArchived)
		return jsonTextResult(list), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "create_agent",
		Description: "Spawn a new coding agent in a workspace with an initial prompt",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createAgentInput) (*sdkmcp.CallToolResult, any, error) {
		ag, err := am.Create(protocol.CreateAgentRequest{
			WorkspaceID: in.WorkspaceID,
			Cwd:         in.Cwd,
			Config: protocol.AgentConfig{
				Provider: in.Provider,
				Model:    in.Model,
			},
			Prompt: in.Prompt,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(ag), nil, nil
	})

	sdkmcp.AddTool(srv, &sdkmcp.Tool{
		Name:        "send_agent_message",
		Description: "Send a follow-up task message to an existing coding agent",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendMessageInput) (*sdkmcp.CallToolResult, any, error) {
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

	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return srv
	}, nil)
	return &Server{mcpServer: srv, handler: handler}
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
