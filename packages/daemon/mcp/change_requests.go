//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionIDHeader carries the calling session's ID on MCP requests, so session-scoped tools know who is calling.
const SessionIDHeader = "X-Kaji-Session-Id"

type changeRequestInput struct {
	URL       string `json:"url" jsonschema:"URL of a pull request on a supported forge"`
	SessionID string `json:"session_id,omitempty" jsonschema:"Your session ID; optional when the MCP connection already identifies the session"`
}

// callerSessionID resolves the calling session from the session's authenticated caller, then the request header, falling back to the explicit tool input.
func callerSessionID(sessionCaller string, req *sdkmcp.CallToolRequest, explicit string) (string, error) {
	if sessionCaller != "" {
		return sessionCaller, nil
	}
	if req != nil && req.Extra != nil && req.Extra.Header != nil {
		if id := strings.TrimSpace(req.Extra.Header.Get(SessionIDHeader)); id != "" {
			return id, nil
		}
	}
	if id := strings.TrimSpace(explicit); id != "" {
		return id, nil
	}
	return "", fmt.Errorf("change request watches report to a session: pass session_id (%w)", errCallerOnly)
}

func registerChangeRequestTools(c *catalog, watches *prwatch.Watches) {
	addTool(c, protocol.KajiToolGroupPullRequests, &sdkmcp.Tool{
		Name:        "subscribe_change_request",
		Description: "Watch a pull request for check failures, passing checks, new comments, reviews, approvals, and closure. Returns the current state and sends future updates after your current turn. Failed checks come once per run, when all of its checks have ended.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in changeRequestInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID, err := callerSessionID(c.caller, req, in.SessionID)
		if err != nil {
			return nil, nil, err
		}
		res, err := watches.Subscribe(ctx, sessionID, in.URL)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, protocol.KajiToolGroupPullRequests, &sdkmcp.Tool{
		Name:        "unsubscribe_change_request",
		Description: "Stop your watch of a pull request and discard its unsent updates.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in changeRequestInput) (*sdkmcp.CallToolResult, any, error) {
		sessionID, err := callerSessionID(c.caller, req, in.SessionID)
		if err != nil {
			return nil, nil, err
		}
		res, err := watches.Unsubscribe(sessionID, in.URL)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
