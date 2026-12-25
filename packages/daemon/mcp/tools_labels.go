//go:build !js

package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type listLabelsInput struct{}

type workspaceLabelsInput struct {
	WorkspaceID string   `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Add         []string `json:"add,omitempty" jsonschema:"Label names to add; names are trimmed and lowercased, and a name no label has yet creates one"`
	Remove      []string `json:"remove,omitempty" jsonschema:"Label names to remove"`
}

type workspaceMuteInput struct {
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace ID; defaults to your own workspace"`
	Muted       bool   `json:"muted" jsonschema:"true mutes the workspace's notifications, false unmutes them"`
	Until       string `json:"until,omitempty" jsonschema:"End of the mute as an RFC 3339 timestamp within a year; omit to mute until unmuted"`
}

// registerLabelTools registers label and notification mute tools: sessions organize workspaces with labels the user filters the sidebar by, and quiet a workspace that would otherwise notify on every round.
func (s *Server) registerLabelTools(c *catalog) {
	const g = protocol.KajiToolGroupWorkspace

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_labels",
		Description: "List the workspace labels with their colours, so you reuse an existing name before adding a new one",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listLabelsInput) (*sdkmcp.CallToolResult, any, error) {
		list, err := s.st.ListLabels()
		if err != nil {
			return nil, nil, err
		}
		if list == nil {
			list = []protocol.WorkspaceLabel{}
		}
		return jsonTextResult(list), nil, nil
	})

	ops := s.deps.Ops
	if ops == nil {
		return
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_workspace_labels",
		Description: "Add and remove labels on your own (or the specified) workspace by name. Names are trimmed, lowercased and de-duplicated; a new name creates a label. The user filters the sidebar by label",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceLabelsInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		res, err := ops.EditWorkspaceLabels(protocol.WorkspaceLabelsEditRequest{WorkspaceID: ws.ID, Add: in.Add, Remove: in.Remove})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_workspace_mute",
		Description: "Mute or unmute notifications for your own (or the specified) workspace. A muted workspace stays in the sidebar and keeps its unread state, but its finishes and errors notify nobody; permission prompts still notify when the user allows it",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in workspaceMuteInput) (*sdkmcp.CallToolResult, any, error) {
		ws, err := s.workspaceOrCaller(c, in.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		mr := protocol.WorkspaceMuteRequest{WorkspaceID: ws.ID, Muted: in.Muted}
		if until := strings.TrimSpace(in.Until); until != "" {
			t, err := time.Parse(time.RFC3339, until)
			if err != nil {
				return nil, nil, fmt.Errorf("until must be an RFC 3339 timestamp: %w", err)
			}
			mr.Until = &t
		}
		saved, err := ops.SetWorkspaceMute(mr)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})
}
