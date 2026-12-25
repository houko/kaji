package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListReviewNotes fetches a workspace's diff review notes, each moved to where its lines now are in the working tree.
func (c *Client) ListReviewNotes(ctx context.Context, workspaceID string) (protocol.ReviewNotesUpdate, error) {
	var out protocol.ReviewNotesUpdate
	err := c.Call(ctx, protocol.MsgReviewNoteListReq, protocol.ReviewNoteListRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// UpsertReviewNotes adds notes to a workspace or rewrites existing ones, returning the workspace's notes.
func (c *Client) UpsertReviewNotes(ctx context.Context, workspaceID string, notes []protocol.ReviewNote) (protocol.ReviewNotesUpdate, error) {
	var out protocol.ReviewNotesUpdate
	err := c.Call(ctx, protocol.MsgReviewNoteUpsertReq, protocol.ReviewNoteUpsertRequest{WorkspaceID: workspaceID, Notes: notes}, &out)
	return out, err
}

// DeleteReviewNotes deletes a workspace's notes with ids, or all of them with all.
func (c *Client) DeleteReviewNotes(ctx context.Context, workspaceID string, ids []string, all bool) (protocol.ReviewNotesUpdate, error) {
	var out protocol.ReviewNotesUpdate
	err := c.Call(ctx, protocol.MsgReviewNoteDeleteReq, protocol.ReviewNoteDeleteRequest{WorkspaceID: workspaceID, IDs: ids, All: all}, &out)
	return out, err
}

// ResolveReviewNotes resolves or reopens notes.
func (c *Client) ResolveReviewNotes(ctx context.Context, workspaceID string, ids []string, resolved bool) (protocol.ReviewNotesUpdate, error) {
	var out protocol.ReviewNotesUpdate
	err := c.Call(ctx, protocol.MsgReviewNoteResolveReq, protocol.ReviewNoteResolveRequest{WorkspaceID: workspaceID, IDs: ids, Resolved: resolved}, &out)
	return out, err
}

// MarkReviewNotesSent records that notes went to a session.
func (c *Client) MarkReviewNotesSent(ctx context.Context, workspaceID string, ids []string) (protocol.ReviewNotesUpdate, error) {
	var out protocol.ReviewNotesUpdate
	err := c.Call(ctx, protocol.MsgReviewNoteMarkSentReq, protocol.ReviewNoteMarkSentRequest{WorkspaceID: workspaceID, IDs: ids}, &out)
	return out, err
}

// RankDiffFiles asks the daemon to order changed files by review importance.
func (c *Client) RankDiffFiles(ctx context.Context, req protocol.CheckoutDiffRankRequest) (protocol.CheckoutDiffRankResponse, error) {
	var out protocol.CheckoutDiffRankResponse
	err := c.Call(ctx, protocol.MsgCheckoutDiffRankReq, req, &out)
	return out, err
}
