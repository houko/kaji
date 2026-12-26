package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReloadSession restarts a session's provider session from its persistence handle.
func (c *Client) ReloadSession(ctx context.Context, sessionID string) (protocol.SessionReloadResponse, error) {
	var out protocol.SessionReloadResponse
	err := c.Call(ctx, protocol.MsgSessionReloadReq, protocol.SessionReloadRequest{SessionID: sessionID}, &out)
	return out, err
}

// SetSessionUsageLimit arms or cancels the continuation of a session stopped by a usage limit, or continues it now.
func (c *Client) SetSessionUsageLimit(ctx context.Context, req protocol.SessionUsageLimitSetRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionUsageLimitSetResponse
	err := c.Call(ctx, protocol.MsgSessionUsageLimitSetReq, req, &out)
	return out.Session, err
}

// SetSessionLimits changes a session's own turn limits, cost cap or budget, or continues it once past the limit it stopped at.
func (c *Client) SetSessionLimits(ctx context.Context, req protocol.SessionLimitsSetRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionLimitsSetResponse
	err := c.Call(ctx, protocol.MsgSessionLimitsSetReq, req, &out)
	return out.Session, err
}

// CompactSession compacts a session's provider context, after its running turn when it is busy; Unsupported reports a provider that cannot compact natively. Handoff starts a fresh session seeded with the chat history instead.
func (c *Client) CompactSession(ctx context.Context, req protocol.SessionCompactRequest) (protocol.SessionCompactResponse, error) {
	var out protocol.SessionCompactResponse
	err := c.Call(ctx, protocol.MsgSessionCompactReq, req, &out)
	return out, err
}

// RemovePermissionRule takes back what the user allowed for the rest of a session.
func (c *Client) RemovePermissionRule(ctx context.Context, req protocol.PermissionRuleRemoveRequest) (protocol.SessionSnapshot, error) {
	var out protocol.PermissionRuleRemoveResponse
	err := c.Call(ctx, protocol.MsgSessionPermissionRuleRemoveReq, req, &out)
	return out.Session, err
}

// SetSessionAutoCompact sets a session's auto-compact override, or follows the daemon default again with a nil setting.
func (c *Client) SetSessionAutoCompact(ctx context.Context, req protocol.SessionAutoCompactSetRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionAutoCompactSetResponse
	err := c.Call(ctx, protocol.MsgSessionAutoCompactSetReq, req, &out)
	return out.Session, err
}

// SendLater keeps a message on the host until its time and sends it then.
func (c *Client) SendLater(ctx context.Context, req protocol.LaterAddRequest) (protocol.SessionSnapshot, error) {
	var out protocol.LaterResponse
	err := c.Call(ctx, protocol.MsgSessionLaterAddReq, req, &out)
	return out.Session, err
}

// ChangeLater sends a message that waits for its time now, or withdraws it.
func (c *Client) ChangeLater(ctx context.Context, req protocol.LaterChangeRequest) (protocol.SessionSnapshot, error) {
	var out protocol.LaterResponse
	err := c.Call(ctx, protocol.MsgSessionLaterChangeReq, req, &out)
	return out.Session, err
}

// CreateSideChat starts a side chat beside a session, sending its first question when one is given.
func (c *Client) CreateSideChat(ctx context.Context, req protocol.SideChatCreateRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SideChatCreateResponse
	err := c.Call(ctx, protocol.MsgSessionSideChatCreateReq, req, &out)
	return out.Session, err
}

// SetSessionGoal sets or replaces a session's goal.
func (c *Client) SetSessionGoal(ctx context.Context, req protocol.SessionGoalSetRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionGoalResponse
	err := c.Call(ctx, protocol.MsgSessionGoalSetReq, req, &out)
	return out.Session, err
}

// UpdateSessionGoal pauses or resumes a session's goal or changes its objective or limits.
func (c *Client) UpdateSessionGoal(ctx context.Context, req protocol.SessionGoalUpdateRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionGoalResponse
	err := c.Call(ctx, protocol.MsgSessionGoalUpdateReq, req, &out)
	return out.Session, err
}

// ReportSessionProgress changes what a session says about its progress.
func (c *Client) ReportSessionProgress(ctx context.Context, req protocol.SessionProgressReport) (protocol.SessionSnapshot, error) {
	var out protocol.SessionProgressResponse
	err := c.Call(ctx, protocol.MsgSessionProgressReportReq, req, &out)
	return out.Session, err
}

// ClearSessionGoal removes a session's goal.
func (c *Client) ClearSessionGoal(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionGoalResponse
	err := c.Call(ctx, protocol.MsgSessionGoalClearReq, protocol.SessionGoalClearRequest{SessionID: sessionID}, &out)
	return out.Session, err
}
