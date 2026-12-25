//go:build !js

package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleMuteLabelsRPC serves notification mute for workspaces and sessions, the workspace tint and name-based label edits.
func (d *Daemon) handleMuteLabelsRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceMuteSetReq:
		var req protocol.WorkspaceMuteRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceMuteSetResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceMute(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceMuteSetResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgSessionMuteSetReq:
		var req protocol.SessionMuteRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionMuteSetResp, sm.RequestID, nil, err)
			return true
		}
		snap, err := d.sessions.SetMute(req)
		d.sendSessionReply(client, protocol.MsgSessionMuteSetResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgWorkspaceColorSetReq:
		var req protocol.WorkspaceColorRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceColorSetResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceColor(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceColorSetResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgWorkspaceLabelsEditReq:
		var req protocol.WorkspaceLabelsEditRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceLabelsEditResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.editWorkspaceLabels(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceLabelsEditResp, sm.RequestID, res, err)
		return true
	}
	return false
}

// setWorkspaceMute mutes or unmutes an active workspace's notifications and broadcasts the result.
func (d *Daemon) setWorkspaceMute(req protocol.WorkspaceMuteRequest) (protocol.Workspace, error) {
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	until, err := protocol.MuteUntil(req.Muted, req.Until, time.Now())
	if err != nil {
		return ws, err
	}
	return d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.Muted, ws.MutedUntil = req.Muted, until })
}

// setWorkspaceColor tints an active workspace with a palette colour, or clears its tint.
func (d *Daemon) setWorkspaceColor(req protocol.WorkspaceColorRequest) (protocol.Workspace, error) {
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	color := strings.ToLower(strings.TrimSpace(req.Color))
	if color != "" && !protocol.ValidColorToken(color) {
		return ws, fmt.Errorf("unknown color %q (one of %s)", req.Color, strings.Join(protocol.ColorTokens, ", "))
	}
	if ws.Color == color {
		return ws, nil
	}
	return d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.Color = color })
}

// labelEdits serializes name-based label edits, so two sessions adding the same new name at once create one label.
var labelEdits sync.Mutex

// editWorkspaceLabels adds and removes an active workspace's labels by name, matching existing labels case-insensitively and creating a label with the next palette colour for an added name none has. Sessions (MCP), plugins and the CLI share it.
func (d *Daemon) editWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	add, err := protocol.NormalizeLabelNames(req.Add)
	if err != nil {
		return protocol.WorkspaceLabelsEditResponse{}, err
	}
	remove, err := protocol.NormalizeLabelNames(req.Remove)
	if err != nil {
		return protocol.WorkspaceLabelsEditResponse{}, err
	}
	if len(add) == 0 && len(remove) == 0 {
		return protocol.WorkspaceLabelsEditResponse{}, errors.New("add or remove is required")
	}
	for _, n := range add {
		if slices.Contains(remove, n) {
			return protocol.WorkspaceLabelsEditResponse{}, fmt.Errorf("label %q is both added and removed", n)
		}
	}

	labelEdits.Lock()
	defer labelEdits.Unlock()
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.WorkspaceLabelsEditResponse{}, err
	}
	labels, err := d.store.ListLabels()
	if err != nil {
		return protocol.WorkspaceLabelsEditResponse{}, err
	}
	// Labels the user named with capitals match their lowercased form; the oldest wins when two differ only in case.
	slices.SortStableFunc(labels, func(a, b protocol.WorkspaceLabel) int { return cmp.Compare(a.Sequence, b.Sequence) })
	byName := make(map[string]protocol.WorkspaceLabel, len(labels))
	for _, l := range labels {
		if n, err := protocol.NormalizeLabelName(l.Name); err == nil {
			if _, seen := byName[n]; !seen {
				byName[n] = l
			}
		}
	}

	var created []protocol.WorkspaceLabel
	ids := slices.Clone(ws.LabelIDs)
	for _, n := range add {
		l, ok := byName[n]
		if !ok {
			l, err = d.store.SaveLabel(protocol.WorkspaceLabel{ID: "lbl-" + uuid.NewString()[:8], Name: n, Color: protocol.NextLabelColor(labels)})
			if err != nil {
				return protocol.WorkspaceLabelsEditResponse{}, err
			}
			labels = append(labels, l)
			byName[n] = l
			created = append(created, l)
		}
		if !slices.Contains(ids, l.ID) {
			ids = append(ids, l.ID)
		}
	}
	for _, n := range remove {
		if l, ok := byName[n]; ok {
			ids = slices.DeleteFunc(ids, func(id string) bool { return id == l.ID })
		}
	}
	for _, l := range created {
		d.broadcastSessionEvent(protocol.MsgLabelUpdateEvent, l)
	}
	if !slices.Equal(ids, ws.LabelIDs) {
		if ws, err = d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.LabelIDs = ids }); err != nil {
			return protocol.WorkspaceLabelsEditResponse{}, err
		}
	}

	names := make([]string, 0, len(ws.LabelIDs))
	for _, id := range ws.LabelIDs {
		for _, l := range labels {
			if l.ID == id {
				names = append(names, l.Name)
				break
			}
		}
	}
	return protocol.WorkspaceLabelsEditResponse{Workspace: ws, Created: created, Labels: names}, nil
}

// workspaceMuted reports whether the workspace's notifications are muted right now, clearing a mute whose end has passed.
func (d *Daemon) workspaceMuted(workspaceID string) bool {
	if workspaceID == "" {
		return false
	}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil || !ok {
		return false
	}
	now := time.Now()
	if ws.MuteExpired(now) {
		if ws, err = d.changeWorkspace(workspaceID, func(ws *protocol.Workspace) {
			if ws.MuteExpired(now) {
				ws.Muted, ws.MutedUntil = false, nil
			}
		}); err != nil {
			return false
		}
	}
	return ws.IsMuted(now)
}

// sessionAttentionMuted reports whether a session's attention is muted, by its own mute or its workspace's.
func (d *Daemon) sessionAttentionMuted(ag protocol.SessionSnapshot) bool {
	sessionMuted := d.sessions.ClearExpiredMute(ag.ID, time.Now())
	return d.workspaceMuted(ag.WorkspaceID) || sessionMuted
}

// finishedNotificationText titles a finished notification "<workspace> · <session>" and says what the workspace's session-written status says when it changed during the turn, else the first sentence of the session's reply.
func (d *Daemon) finishedNotificationText(n *protocol.AttentionNotification, ag protocol.SessionSnapshot, assistant string) {
	var ws *protocol.Workspace
	if w, ok, err := d.store.GetWorkspace(ag.WorkspaceID); err == nil && ok {
		ws = &w
	}
	d.finishedNotificationTextWithWorkspace(n, ag, ws, assistant)
}

func (d *Daemon) finishedNotificationTextWithWorkspace(n *protocol.AttentionNotification, ag protocol.SessionSnapshot, ws *protocol.Workspace, assistant string) {
	if ws != nil && strings.TrimSpace(ws.Title) != "" {
		n.Title = protocol.WorkspaceSessionTitle(ws.Title, ag.Title)
	}
	if body := protocol.FinishedNotificationBody(ws, d.sessions.TurnStartedAt(ag.ID), assistant); body != "" {
		n.Body = body
	}
}
