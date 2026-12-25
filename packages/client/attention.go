package client

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SendClientHeartbeat reports this client's presence (visibility, focused session/terminal, last user activity). The daemon does not answer it.
func (c *Client) SendClientHeartbeat(ctx context.Context, hb protocol.ClientHeartbeat) error {
	if !c.Connected() {
		return errors.New("not connected")
	}
	data, err := protocol.MarshalSessionPayload(hb)
	if err != nil {
		return err
	}
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: protocol.MsgClientHeartbeat, Data: data})
	if err != nil {
		return err
	}
	envBytes, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		return err
	}
	return c.writeRaw(ctx, websocket.MessageText, envBytes)
}

// ClearSessionAttention marks the sessions' unread finish or error as read.
func (c *Client) ClearSessionAttention(ctx context.Context, sessionIDs ...string) ([]protocol.SessionSnapshot, error) {
	var out protocol.ClearSessionAttentionResponse
	err := c.Call(ctx, protocol.MsgClearSessionAttentionReq, protocol.ClearSessionAttentionRequest{SessionID: sessionIDs}, &out)
	return out.Sessions, err
}

// ClearWorkspaceAttention marks every session of the workspace as read and returns the cleared session IDs.
func (c *Client) ClearWorkspaceAttention(ctx context.Context, workspaceID string) ([]string, error) {
	var out protocol.WorkspaceClearAttentionResponse
	err := c.Call(ctx, protocol.MsgWorkspaceClearAttentionReq, protocol.WorkspaceClearAttentionRequest{WorkspaceID: workspaceID}, &out)
	return out.ClearedSessionIDs, err
}

// MarkWorkspaceUnread marks the workspace's latest settled session as unread and returns its ID.
func (c *Client) MarkWorkspaceUnread(ctx context.Context, workspaceID string) (string, error) {
	var out protocol.WorkspaceMarkUnreadResponse
	err := c.Call(ctx, protocol.MsgWorkspaceMarkUnreadReq, protocol.WorkspaceMarkUnreadRequest{WorkspaceID: workspaceID}, &out)
	return out.MarkedSessionID, err
}
