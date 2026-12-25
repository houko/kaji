package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RunReview starts a review session on a session's changes, or joins the review of that session still running.
func (c *Client) RunReview(ctx context.Context, req protocol.ReviewRunRequest) (protocol.ReviewRunResponse, error) {
	var out protocol.ReviewRunResponse
	err := c.Call(ctx, protocol.MsgReviewRunReq, req, &out)
	return out, err
}

// ListReviews lists a workspace's review runs, newest first.
func (c *Client) ListReviews(ctx context.Context, workspaceID string) ([]protocol.ReviewRun, error) {
	var out protocol.ReviewListResponse
	err := c.Call(ctx, protocol.MsgReviewListReq, protocol.ReviewListRequest{WorkspaceID: workspaceID}, &out)
	return out.Runs, err
}

// ReviewChecks lists the checks a workspace's reviews can apply.
func (c *Client) ReviewChecks(ctx context.Context, workspaceID string) (protocol.ReviewChecksResponse, error) {
	var out protocol.ReviewChecksResponse
	err := c.Call(ctx, protocol.MsgReviewChecksReq, protocol.ReviewChecksRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// SendReview sends a finished review's open findings to the reviewed session.
func (c *Client) SendReview(ctx context.Context, reviewID string) (protocol.ReviewRun, error) {
	var out protocol.ReviewRun
	err := c.Call(ctx, protocol.MsgReviewSendReq, protocol.ReviewRunTarget{ReviewID: reviewID}, &out)
	return out, err
}

// AcknowledgeReview dismisses a finished review's card and archives its reviewer.
func (c *Client) AcknowledgeReview(ctx context.Context, reviewID string) (protocol.ReviewRun, error) {
	var out protocol.ReviewRun
	err := c.Call(ctx, protocol.MsgReviewAckReq, protocol.ReviewRunTarget{ReviewID: reviewID}, &out)
	return out, err
}
