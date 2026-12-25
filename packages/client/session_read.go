package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadSession answers a question from another session's conversation (read_session); req.SessionID may name a session on a connected host as serverId/sessionId.
func (c *Client) ReadSession(ctx context.Context, req protocol.SessionReadRequest) (protocol.SessionReadResult, error) {
	var out protocol.SessionReadResult
	err := c.Call(ctx, protocol.MsgSessionReadReq, req, &out)
	return out, err
}

// SessionBrief returns what Kaji told session sessionID at its start, besides its task rules.
func (c *Client) SessionBrief(ctx context.Context, sessionID string) (protocol.SessionBrief, error) {
	var out protocol.SessionBrief
	err := c.Call(ctx, protocol.MsgSessionBriefReq, protocol.SessionBriefRequest{SessionID: sessionID}, &out)
	return out, err
}
