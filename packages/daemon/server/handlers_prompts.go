//go:build !js

package server

import (
	"context"
	"encoding/json"

	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handlePromptsRPC serves the saved prompt library: list the prompts a workspace can use, edit the daemon's own, and render or run one. Edits push MsgPromptsChangedEvent so every client lists the library again.
func (d *Daemon) handlePromptsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPromptListReq:
		var req protocol.PromptListRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptListResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.listPrompts(req)
		d.sendSessionReply(client, protocol.MsgPromptListResp, sm.RequestID, resp, err)
	case protocol.MsgPromptUpsertReq:
		var req protocol.PromptUpsertRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptUpsertResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.prompts.Save(req.Prompt)
		d.sendSessionReply(client, protocol.MsgPromptUpsertResp, sm.RequestID, protocol.PromptUpsertResponse{Prompt: saved}, err)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptDeleteReq:
		var req protocol.PromptDeleteRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptDeleteResp, sm.RequestID, nil, err)
			return true
		}
		err := d.prompts.Delete(req.Name)
		d.sendSessionReply(client, protocol.MsgPromptDeleteResp, sm.RequestID, map[string]bool{"deleted": err == nil}, err)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptRenderReq:
		var req protocol.PromptRenderRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptRenderResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.prompts.Render(ctx, req)
		d.sendSessionReply(client, protocol.MsgPromptRenderResp, sm.RequestID, resp, err)
	case protocol.MsgPromptRunReq:
		var req protocol.PromptRunRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptRunResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.prompts.Run(ctx, req, prompts.RunOptions{})
		d.sendSessionReply(client, protocol.MsgPromptRunResp, sm.RequestID, resp, err)
		d.wakeOnUserInput(resp.Session, err, resp.Text)
	default:
		return false
	}
	return true
}

// listPrompts lists the prompts of req's workspace, or the daemon's and built-in ones without one.
func (d *Daemon) listPrompts(req protocol.PromptListRequest) (protocol.PromptListResponse, error) {
	ws, err := d.prompts.Workspace(req.WorkspaceID)
	if err != nil {
		return protocol.PromptListResponse{}, err
	}
	list, repoErr, err := d.prompts.List(ws)
	if err != nil {
		return protocol.PromptListResponse{}, err
	}
	resp := protocol.PromptListResponse{Prompts: list}
	if repoErr != nil {
		resp.RepoError = repoErr.Error()
	}
	return resp, nil
}
