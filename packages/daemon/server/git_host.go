//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitHostWorkspace returns the directory of the workspace a git_host request names.
func (d *Daemon) gitHostWorkspace(id string) (string, error) {
	ws, ok, err := d.store.GetWorkspace(id)
	if err != nil {
		return "", err
	}
	if !ok || ws.Archived {
		return "", errors.New("workspace not found")
	}
	return ws.Cwd, nil
}

// handleGitHostRPC serves the git_host.* requests of a client's Git view.
func (d *Daemon) handleGitHostRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgGitHostRunReq:
		var req protocol.GitHostRunRequest
		var part protocol.GitHostRunPart
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			part, err = d.gitHost.Run(ctx, client.id, req)
		}
		d.sendSessionReply(client, protocol.MsgGitHostRunResp, sm.RequestID, part, err)
	case protocol.MsgGitHostReadReq:
		var req protocol.GitHostRunID
		var part protocol.GitHostRunPart
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			part, err = d.gitHost.Read(ctx, client.id, req.RunID)
		}
		d.sendSessionReply(client, protocol.MsgGitHostReadResp, sm.RequestID, part, err)
	case protocol.MsgGitHostCancelReq:
		var req protocol.GitHostRunID
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			err = d.gitHost.Cancel(ctx, client.id, req.RunID)
		}
		d.sendSessionReply(client, protocol.MsgGitHostCancelResp, sm.RequestID, map[string]bool{"cancelled": err == nil}, err)
	case protocol.MsgGitHostFileReq:
		var req protocol.GitHostFileRequest
		var resp protocol.GitHostFileResponse
		err := json.Unmarshal(sm.Data, &req)
		if err == nil {
			resp, err = d.gitHost.File(ctx, client.id, req)
		}
		d.sendSessionReply(client, protocol.MsgGitHostFileResp, sm.RequestID, resp, err)
	default:
		return false
	}
	return true
}
