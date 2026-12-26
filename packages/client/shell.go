package client

import (
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListProjectSuggestions asks the host for folders the user already ran sessions in, grouped by repository root.
func (c *Client) ListProjectSuggestions(ctx context.Context, req protocol.ProjectSuggestionsRequest) (protocol.ProjectSuggestionsResponse, error) {
	var out protocol.ProjectSuggestionsResponse
	return out, c.Call(ctx, protocol.MsgProjectSuggestReq, req, &out)
}

// CreateProjectDirectory creates name inside parentPath on the host and registers it as a project. A host-side failure returns the response with its ErrorCode and an error carrying its message.
func (c *Client) CreateProjectDirectory(ctx context.Context, parentPath, name string) (protocol.ProjectCreateDirectoryResponse, error) {
	var out protocol.ProjectCreateDirectoryResponse
	if err := c.Call(ctx, protocol.MsgProjectCreateDirReq, protocol.ProjectCreateDirectoryRequest{ParentPath: parentPath, Name: name}, &out); err != nil {
		return out, err
	}
	if out.Error != "" {
		return out, errors.New(out.Error)
	}
	return out, nil
}

// ProjectIcon asks the host for the icon among a project's files; the response is empty when the project has none. Only hosts that advertise ServerFeatures.ProjectIcons answer it.
func (c *Client) ProjectIcon(ctx context.Context, projectID string) (protocol.ProjectIconResponse, error) {
	var out protocol.ProjectIconResponse
	return out, c.Call(ctx, protocol.MsgProjectIconReq, protocol.ProjectIconRequest{ProjectID: projectID}, &out)
}

// SuggestProjectSetup asks the host for the command that installs a project's dependencies in a new worktree; it is empty when there is none to suggest. Only hosts that advertise ServerFeatures.ProjectSetupSuggest answer it.
func (c *Client) SuggestProjectSetup(ctx context.Context, projectID string) (string, error) {
	var out protocol.ProjectSetupSuggestResponse
	err := c.Call(ctx, protocol.MsgProjectSetupSuggestReq, protocol.ProjectSetupSuggestRequest{ProjectID: projectID}, &out)
	return out.Command, err
}
