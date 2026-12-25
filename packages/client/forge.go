package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ForgeInfo returns the forge hosting cwd's origin remote, or nil when none is recognized.
func (c *Client) ForgeInfo(ctx context.Context, cwd string) (*protocol.ForgeInfo, error) {
	var out *protocol.ForgeInfo
	err := c.Call(ctx, protocol.MsgForgeInfoReq, protocol.ForgeInfoRequest{Cwd: cwd}, &out)
	return out, err
}

// GitHubAccounts reports whether the host has gh and which GitHub hosts it is signed in to.
func (c *Client) GitHubAccounts(ctx context.Context) (protocol.ForgeAccounts, error) {
	var out protocol.ForgeAccounts
	err := c.Call(ctx, protocol.MsgForgeAccountsReq, struct{}{}, &out)
	return out, err
}

// SearchForgeItems searches open issues and change requests of cwd's forge repository.
func (c *Client) SearchForgeItems(ctx context.Context, req protocol.ForgeSearchRequest) ([]protocol.ForgeItem, error) {
	var out []protocol.ForgeItem
	err := c.Call(ctx, protocol.MsgForgeSearchReq, req, &out)
	return out, err
}

// GetForgeItem fetches one issue or change request by number.
func (c *Client) GetForgeItem(ctx context.Context, cwd, kind string, number int) (*protocol.ForgeItem, error) {
	var out protocol.ForgeItem
	if err := c.Call(ctx, protocol.MsgForgeItemReq, protocol.ForgeItemRequest{Cwd: cwd, Kind: kind, Number: number}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetChangeRequestAutoMerge enables or disables auto-merge on a change request.
func (c *Client) SetChangeRequestAutoMerge(ctx context.Context, req protocol.ForgeAutoMergeRequest) error {
	return c.Call(ctx, protocol.MsgForgeAutoMergeReq, req, nil)
}

// MergeChangeRequest merges a change request with method ("merge", "squash", or "rebase").
func (c *Client) MergeChangeRequest(ctx context.Context, cwd string, number int, method string) error {
	return c.Call(ctx, protocol.MsgCheckoutPRMergeReq, map[string]any{"cwd": cwd, "number": number, "method": method}, nil)
}

// ReplyToPRThread posts a reply to a review thread of a change request.
func (c *Client) ReplyToPRThread(ctx context.Context, req protocol.ForgePRThreadReplyRequest) error {
	return c.Call(ctx, protocol.MsgForgePRThreadReplyReq, req, nil)
}

// SetPRThreadResolved resolves or reopens a review thread of a change request.
func (c *Client) SetPRThreadResolved(ctx context.Context, req protocol.ForgePRThreadResolveRequest) error {
	return c.Call(ctx, protocol.MsgForgePRThreadResolveReq, req, nil)
}

// SubmitPRReview submits a review (comment, approval or change request) with optional inline comments.
func (c *Client) SubmitPRReview(ctx context.Context, req protocol.ForgePRReviewRequest) error {
	return c.Call(ctx, protocol.MsgForgePRReviewSubmitReq, req, nil)
}

// ListSessionPRRefs lists the change requests linked to a session from its output, or every session's for an empty id.
func (c *Client) ListSessionPRRefs(ctx context.Context, sessionID string) ([]protocol.SessionPRRef, error) {
	var out []protocol.SessionPRRef
	err := c.Call(ctx, protocol.MsgSessionPRRefListReq, map[string]string{"sessionId": sessionID}, &out)
	return out, err
}
