package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// CreateWorktreeWithOptions creates a worktree in one of the Paseo modes: branch off a ref or a PR head, check out a branch, or check out a PR.
func (c *Client) CreateWorktreeWithOptions(ctx context.Context, req protocol.WorktreeCreateRequest) (protocol.WorktreeCreateResult, error) {
	var out protocol.WorktreeCreateResult
	err := c.Call(ctx, protocol.MsgWorktreeCreateReq, req, &out)
	return out, err
}

// ArchiveWorktree removes a worktree's directory, keeping its branch; dirty worktrees are refused unless force is set. A worktree holding gitignored files the main checkout lacks is refused with a *protocol.AtRiskLocalFilesError.
func (c *Client) ArchiveWorktree(ctx context.Context, req protocol.WorktreeArchiveRequest) (protocol.WorktreeArchiveResult, error) {
	var out protocol.WorktreeArchiveResult
	if err := c.Call(ctx, protocol.MsgWorktreeArchiveReq, req, &out); err != nil {
		return out, err
	}
	if out.ErrorCode == protocol.ArchiveErrAtRiskLocalFiles && out.LocalFiles != nil {
		return out, &protocol.AtRiskLocalFilesError{Path: out.Path, Files: *out.LocalFiles}
	}
	return out, nil
}

// TrustWorkspace allows setup hooks and scripts for a workspace checked out from a fork's pull request.
func (c *Client) TrustWorkspace(ctx context.Context, workspaceID string) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceTrustReq, map[string]string{"workspaceId": workspaceID}, &out)
	return out, err
}

// PRTimeline fetches the reviews, comments and review threads of a pull request (number 0: the current branch's).
func (c *Client) PRTimeline(ctx context.Context, cwd string, number int) (protocol.PRTimeline, error) {
	var out protocol.PRTimeline
	err := c.Call(ctx, protocol.MsgForgePRTimelineReq, map[string]any{"cwd": cwd, "number": number}, &out)
	return out, err
}

// SubscribeChangeRequest makes a session watch a pull request URL.
func (c *Client) SubscribeChangeRequest(ctx context.Context, sessionID, url string) (protocol.ChangeRequestSubscription, error) {
	var out protocol.ChangeRequestSubscription
	err := c.Call(ctx, protocol.MsgChangeRequestSubscribeReq, protocol.ChangeRequestWatchRequest{SessionID: sessionID, URL: url}, &out)
	return out, err
}

// UnsubscribeChangeRequest stops a session's watch of a pull request URL.
func (c *Client) UnsubscribeChangeRequest(ctx context.Context, sessionID, url string) (protocol.ChangeRequestUnsubscription, error) {
	var out protocol.ChangeRequestUnsubscription
	err := c.Call(ctx, protocol.MsgChangeRequestUnsubReq, protocol.ChangeRequestWatchRequest{SessionID: sessionID, URL: url}, &out)
	return out, err
}

// ListChangeRequestWatches lists PR watches, of one session or (sessionID "") all.
func (c *Client) ListChangeRequestWatches(ctx context.Context, sessionID string) ([]protocol.ChangeRequestWatch, error) {
	var out []protocol.ChangeRequestWatch
	err := c.Call(ctx, protocol.MsgChangeRequestWatchListReq, map[string]string{"sessionId": sessionID}, &out)
	return out, err
}
