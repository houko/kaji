//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agent/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AgentIDHeader carries the calling agent's ID on MCP requests, so agent-scoped tools know who is calling.
const AgentIDHeader = "X-Kaji-Agent-Id"

type changeRequestInput struct {
	URL     string `json:"url" jsonschema:"URL of a pull request on a supported forge"`
	AgentID string `json:"agent_id,omitempty" jsonschema:"Your agent ID; optional when the MCP connection already identifies the agent"`
}

// callerAgentID resolves the calling agent from the session's authenticated caller, then the request header, falling back to the explicit tool input.
func callerAgentID(sessionCaller string, req *sdkmcp.CallToolRequest, explicit string) (string, error) {
	if sessionCaller != "" {
		return sessionCaller, nil
	}
	if req != nil && req.Extra != nil && req.Extra.Header != nil {
		if id := strings.TrimSpace(req.Extra.Header.Get(AgentIDHeader)); id != "" {
			return id, nil
		}
	}
	if id := strings.TrimSpace(explicit); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("change request watches report to an agent: pass agent_id (%w)", errCallerOnly)
}

func registerChangeRequestTools(c *catalog, watches *prwatch.Watches) {
	addTool(c, protocol.KajiToolGroupPullRequests, &sdkmcp.Tool{
		Name:        "subscribe_change_request",
		Description: "Watch a pull request for check failures, passing checks, new comments, reviews, approvals, and closure. Returns the current state and sends future updates after your current turn.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in changeRequestInput) (*sdkmcp.CallToolResult, any, error) {
		agentID, err := callerAgentID(c.caller, req, in.AgentID)
		if err != nil {
			return nil, nil, err
		}
		res, err := watches.Subscribe(ctx, agentID, in.URL)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, protocol.KajiToolGroupPullRequests, &sdkmcp.Tool{
		Name:        "unsubscribe_change_request",
		Description: "Stop your watch of a pull request and discard its unsent updates.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in changeRequestInput) (*sdkmcp.CallToolResult, any, error) {
		agentID, err := callerAgentID(c.caller, req, in.AgentID)
		if err != nil {
			return nil, nil, err
		}
		res, err := watches.Unsubscribe(agentID, in.URL)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
