//go:build !js

package mcp

import (
	"context"
	"errors"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type regenerateTitleInput struct {
	AgentID     string `json:"agentId,omitempty" jsonschema:"Agent whose title to regenerate; from an agent, omitting both IDs means yourself"`
	WorkspaceID string `json:"workspaceId,omitempty" jsonschema:"Workspace whose title to regenerate (its branch keeps its name)"`
	Force       bool   `json:"force,omitempty" jsonschema:"Also replace a title the user chose"`
}

// registerTitleTools adds regenerate_title, which rewrites an agent or workspace title with the metadata model.
func (s *Server) registerTitleTools(c *catalog) {
	am, ops := s.agents, s.deps.Ops
	addTool(c, protocol.KajiToolGroupWorkspace, &sdkmcp.Tool{
		Name:        "regenerate_title",
		Description: "Regenerate the title of an agent (from its first prompt and reply) or a workspace (from its first prompt) with the metadata model. A title the user chose is kept unless force is set; use update_agent or rename_workspace to set a title yourself",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in regenerateTitleInput) (*sdkmcp.CallToolResult, any, error) {
		agentID, workspaceID := strings.TrimSpace(in.AgentID), strings.TrimSpace(in.WorkspaceID)
		switch {
		case agentID != "" && workspaceID != "":
			return nil, nil, errors.New("pass agentId or workspaceId, not both")
		case workspaceID != "":
			// Renaming a workspace needs workspace.manage (rename_workspace), so a workspace.write principal may only regenerate agent titles.
			if err := c.authorize("rename_workspace"); err != nil {
				return nil, nil, err
			}
			if ops == nil {
				return nil, nil, errors.New("workspace operations are not available")
			}
			ws, err := ops.RegenerateWorkspaceTitle(ctx, workspaceID, in.Force)
			if err != nil {
				return nil, nil, err
			}
			return jsonTextResult(map[string]any{"workspaceId": ws.ID, "title": ws.Title, "titleSource": ws.TitleSource}), nil, nil
		case agentID == "":
			if c.caller == "" {
				return nil, nil, errors.New("agentId or workspaceId is required")
			}
			agentID = c.caller
		}
		ag, err := am.RegenerateTitle(ctx, agentID, in.Force)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"agentId": ag.ID, "title": ag.Title, "titleSource": ag.TitleSource}), nil, nil
	})
}
