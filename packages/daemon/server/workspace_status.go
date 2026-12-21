//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleWorkspaceStatusRPC serves the workspace status comment (Orca worktree checkpoints).
func (d *Daemon) handleWorkspaceStatusRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceStatusSetReq:
		var req protocol.WorkspaceStatusRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceStatusSetResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceStatus(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceStatusSetResp, sm.RequestID, ws, err)
		return true
	}
	return false
}

// setWorkspaceStatus applies a status comment and board column patch to an active workspace and broadcasts the result. CommentUpdatedAt moves only when the comment text changes.
func (d *Daemon) setWorkspaceStatus(req protocol.WorkspaceStatusRequest) (protocol.Workspace, error) {
	if req.Comment == nil && req.BoardStatus == nil {
		return protocol.Workspace{}, errors.New("comment or boardStatus is required")
	}
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if req.BoardStatus != nil {
		if !protocol.ValidBoardStatus(*req.BoardStatus) {
			return ws, fmt.Errorf("invalid board status %q (todo, in_progress, in_review or done)", *req.BoardStatus)
		}
		ws.BoardStatus = *req.BoardStatus
	}
	if req.Comment != nil {
		comment, err := protocol.NormalizeWorkspaceComment(*req.Comment)
		if err != nil {
			return ws, err
		}
		if comment != ws.Comment {
			ws.Comment = comment
			ws.CommentUpdatedAt = nil
			if comment != "" {
				now := time.Now().UTC()
				ws.CommentUpdatedAt = &now
			}
		}
	}
	saved, err := d.store.SaveWorkspace(ws)
	if err != nil {
		return ws, err
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return saved, nil
}

// workspaceCreator is the surface a workspace created over this connection is recorded as.
func workspaceCreator(client *wsClient) protocol.WorkspaceProvenance {
	platform := ""
	if info := client.meta.clientInfo; info != nil {
		platform = info.Platform
	}
	return protocol.WorkspaceCreatorFor(client.clientType, platform)
}

// maxWorkspaceNesting bounds the parent chain walked while validating a parent, so a corrupt chain cannot loop.
const maxWorkspaceNesting = 64

// validateWorkspaceParent checks that parentID may hold workspace wsID ("" for a workspace not created yet): the parent exists, is not archived, belongs to projectID, and wsID is not among its ancestors.
func validateWorkspaceParent(get func(id string) (protocol.Workspace, bool, error), wsID, parentID, projectID string) error {
	parent, ok, err := get(parentID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("parent workspace not found: %s", parentID)
	}
	if parent.Archived {
		return fmt.Errorf("parent workspace %s is archived", parentID)
	}
	if parent.ProjectID != projectID {
		return fmt.Errorf("parent workspace %s belongs to another project", parentID)
	}
	id := parentID
	for depth := 0; id != ""; depth++ {
		if wsID != "" && id == wsID {
			return fmt.Errorf("workspace %s cannot be nested under its own descendant %s", wsID, parentID)
		}
		if depth >= maxWorkspaceNesting {
			return fmt.Errorf("parent workspace %s is nested too deeply", parentID)
		}
		w, ok, err := get(id)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		id = w.ParentWorkspaceID
	}
	return nil
}
