//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireTitleGenerator gives sessions their generated titles: one-shot structured generations on the metadata generation models, falling back to the session's own model. Config and provider reloads apply to the next title.
func (d *Daemon) wireTitleGenerator() {
	d.sessions.SetTitleGenerator(func(ctx context.Context, req session.TitleRequest) (string, error) {
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model, ThinkingOptionID: req.ThinkingOption}
		}
		return d.metadataService().GenerateSessionTitle(ctx, req.Cwd, req.Prompt, req.Reply, current)
	})
}

// handleTitleRPC serves the session and workspace Regenerate title requests.
func (d *Daemon) handleTitleRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionTitleRegenerateReq:
		var req protocol.SessionTitleRegenerateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionTitleRegenerateResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.sessions.RegenerateTitle(ctx, req.SessionID, req.Force)
		d.sendSessionReply(client, protocol.MsgSessionTitleRegenerateResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgWorkspaceTitleRegenerateReq:
		var req protocol.WorkspaceTitleRegenerateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceTitleRegenerateResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.regenerateWorkspaceTitle(ctx, req.WorkspaceID, req.Force)
		d.sendSessionReply(client, protocol.MsgWorkspaceTitleRegenerateResp, sm.RequestID, ws, err)
		return true
	}
	return false
}

// renameWorkspace sets a workspace title chosen by the user or a session; an empty title clears it back to the branch or directory name, which Kaji owns again.
func (d *Daemon) renameWorkspace(workspaceID, title string) (protocol.Workspace, error) {
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, errors.New("workspace not found")
	}
	if title = strings.TrimSpace(title); title == "" {
		ws.Title, ws.TitleSource = protocol.WorkspacePlaceholderTitle(ws.Branch, ws.Cwd), protocol.TitleSourceAuto
	} else {
		ws.Title, ws.TitleSource = title, protocol.TitleSourceUser
	}
	saved, err := d.store.SaveWorkspace(ws)
	if err == nil {
		d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	return saved, err
}

// regenerateWorkspaceTitle replaces a workspace title with one generated from the workspace's first prompt. Unlike naming a new workspace it never renames the branch. A user-set title is refused unless force is set, and a rename made while the model ran wins.
func (d *Daemon) regenerateWorkspaceTitle(ctx context.Context, workspaceID string, force bool) (protocol.Workspace, error) {
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, errors.New("workspace not found")
	}
	if ws.UserTitled() && !force {
		return protocol.Workspace{}, session.ErrUserTitle
	}
	prompt, err := d.workspaceFirstPrompt(ws)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if prompt == "" {
		return protocol.Workspace{}, errors.New("the workspace has no prompt to title it from yet")
	}
	name, err := d.metadataService().GenerateWorkspaceName(ctx, ws.Cwd, prompt, d.metadataSelectionForCwd(ws.Cwd))
	if err != nil {
		return protocol.Workspace{}, err
	}
	cur, ok, err := d.store.GetWorkspace(workspaceID)
	switch {
	case err != nil:
		return protocol.Workspace{}, err
	case !ok:
		return protocol.Workspace{}, errors.New("workspace not found")
	case cur.Title != ws.Title:
		return protocol.Workspace{}, session.ErrTitleChanged
	case cur.UserTitled() && !force:
		return protocol.Workspace{}, session.ErrUserTitle
	}
	cur.Title, cur.TitleSource = name.Title, protocol.TitleSourceAuto
	saved, err := d.store.SaveWorkspace(cur)
	if err == nil {
		d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	return saved, err
}

// workspaceFirstPrompt is the prompt a workspace was started with: the first prompt of its oldest session that has one (side chats aside), else the arena prompt.
func (d *Daemon) workspaceFirstPrompt(ws protocol.Workspace) (string, error) {
	sessions := d.sessions.List(ws.ID, true)
	slices.SortFunc(sessions, func(a, b protocol.SessionSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, a := range sessions {
		if a.SideChatOf != "" {
			continue
		}
		prompt, _, err := d.store.FirstExchange(a.ID)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(prompt) != "" {
			return prompt, nil
		}
	}
	return strings.TrimSpace(ws.ArenaPrompt), nil
}
