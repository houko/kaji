package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// GoogleWorkStatus returns the daemon's current Google Workspace connection state.
func (c *Client) GoogleWorkStatus(ctx context.Context) (protocol.GoogleWorkStatusResponse, error) {
	var out protocol.GoogleWorkStatusResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkStatusReq, nil, &out)
}

// GoogleWorkImportClient validates and stores a Google Desktop OAuth client JSON on the daemon.
func (c *Client) GoogleWorkImportClient(ctx context.Context, rawJSON []byte) (protocol.GoogleWorkImportClientResponse, error) {
	var out protocol.GoogleWorkImportClientResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkImportClientReq, protocol.GoogleWorkImportClientRequest{RawJSON: rawJSON}, &out)
}

// GoogleWorkConnectStart opens the daemon's loopback OAuth listener and returns the browser authorization URL.
func (c *Client) GoogleWorkConnectStart(ctx context.Context, access protocol.GoogleWorkAccess) (protocol.GoogleWorkConnectStartResponse, error) {
	var out protocol.GoogleWorkConnectStartResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkConnectStartReq, protocol.GoogleWorkConnectStartRequest{Access: access}, &out)
}

// GoogleWorkConnectCancel cancels an in-flight OAuth flow on the daemon.
func (c *Client) GoogleWorkConnectCancel(ctx context.Context, flowID string) (protocol.GoogleWorkConnectCancelResponse, error) {
	var out protocol.GoogleWorkConnectCancelResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkConnectCancelReq, protocol.GoogleWorkConnectCancelRequest{FlowID: flowID}, &out)
}

// GoogleWorkDisconnect removes stored Google Workspace credentials from the daemon.
func (c *Client) GoogleWorkDisconnect(ctx context.Context) (protocol.GoogleWorkDisconnectResponse, error) {
	var out protocol.GoogleWorkDisconnectResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkDisconnectReq, nil, &out)
}

// GoogleWorkRecent lists recent items for a Google Workspace product.
func (c *Client) GoogleWorkRecent(ctx context.Context, product protocol.GoogleWorkProduct) (protocol.GoogleWorkRecentResponse, error) {
	var out protocol.GoogleWorkRecentResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkRecentReq, protocol.GoogleWorkRecentRequest{Product: product}, &out)
}

// GoogleWorkCreate creates a new resource in Google Drive, Docs, Sheets, Slides, Calendar, or Meet.
func (c *Client) GoogleWorkCreate(ctx context.Context, req protocol.GoogleWorkCreateRequest) (protocol.GoogleWorkCreateResponse, error) {
	var out protocol.GoogleWorkCreateResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkCreateReq, req, &out)
}

// GoogleWorkMailDraft saves a new Gmail draft on the connected account.
func (c *Client) GoogleWorkMailDraft(ctx context.Context, req protocol.GoogleWorkMailDraftRequest) (protocol.GoogleWorkMailDraftResponse, error) {
	var out protocol.GoogleWorkMailDraftResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkMailDraftReq, req, &out)
}

// GoogleWorkMailReview verifies that a Gmail draft has not changed since it was created.
func (c *Client) GoogleWorkMailReview(ctx context.Context, draft protocol.GoogleWorkDraft) (protocol.GoogleWorkMailReviewResponse, error) {
	var out protocol.GoogleWorkMailReviewResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkMailReviewReq, protocol.GoogleWorkMailReviewRequest{Draft: draft}, &out)
}

// GoogleWorkMailSend sends a previously reviewed Gmail draft.
func (c *Client) GoogleWorkMailSend(ctx context.Context, draft protocol.GoogleWorkDraft) (protocol.GoogleWorkMailSendResponse, error) {
	var out protocol.GoogleWorkMailSendResponse
	return out, c.Call(ctx, protocol.MsgGoogleWorkMailSendReq, protocol.GoogleWorkMailSendRequest{Draft: draft}, &out)
}
