package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Metadata generation ---

// GenerateCommitMessage asks the daemon's metadata model to draft a commit message for cwd's staged changes, or all uncommitted changes when nothing is staged.
func (c *Client) GenerateCommitMessage(ctx context.Context, cwd string) (string, error) {
	var out protocol.MetadataCommitMessageResponse
	err := c.Call(ctx, protocol.MsgMetadataCommitMessageReq, protocol.MetadataCommitMessageRequest{Cwd: cwd}, &out)
	return out.Message, err
}

// GeneratePullRequestText asks the daemon's metadata model to draft a pull request title and body from the diff against baseRef.
func (c *Client) GeneratePullRequestText(ctx context.Context, cwd, baseRef string) (protocol.MetadataPullRequestResponse, error) {
	var out protocol.MetadataPullRequestResponse
	err := c.Call(ctx, protocol.MsgMetadataPullRequestReq, protocol.MetadataPullRequestRequest{Cwd: cwd, BaseRef: baseRef}, &out)
	return out, err
}

// ImprovePrompt asks the daemon's metadata model for a clearer wording of prompt, a draft for a session in cwd. Its code, mentions, addresses and file paths stay as they are.
func (c *Client) ImprovePrompt(ctx context.Context, cwd, prompt string) (string, error) {
	var out protocol.MetadataImprovePromptResponse
	err := c.Call(ctx, protocol.MsgMetadataImprovePromptReq, protocol.MetadataImprovePromptRequest{Cwd: cwd, Prompt: prompt}, &out)
	return out.Prompt, err
}

// RegenerateSessionTitle asks the daemon's metadata model for a new session title from its first prompt and reply. A user-set title is replaced only with force.
func (c *Client) RegenerateSessionTitle(ctx context.Context, sessionID string, force bool) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgSessionTitleRegenerateReq, protocol.SessionTitleRegenerateRequest{SessionID: sessionID, Force: force}, &out)
	return out, err
}

// RegenerateWorkspaceTitle asks the daemon's metadata model for a new workspace title from its first prompt; the branch keeps its name. A user-set title is replaced only with force.
func (c *Client) RegenerateWorkspaceTitle(ctx context.Context, workspaceID string, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	err := c.Call(ctx, protocol.MsgWorkspaceTitleRegenerateReq, protocol.WorkspaceTitleRegenerateRequest{WorkspaceID: workspaceID, Force: force}, &out)
	return out, err
}

// TranslateReply asks the daemon's metadata model for a session's reply in another language. Code, links and file paths stay as they are.
func (c *Client) TranslateReply(ctx context.Context, req protocol.MetadataTranslateRequest) (string, error) {
	var out protocol.MetadataTranslateResponse
	err := c.Call(ctx, protocol.MsgMetadataTranslateReq, req, &out)
	return out.Text, err
}

// SuggestReplies asks the daemon's metadata model what the user may want to say after the last turn of a session.
func (c *Client) SuggestReplies(ctx context.Context, sessionID string) ([]string, error) {
	var out protocol.MetadataSuggestRepliesResponse
	err := c.Call(ctx, protocol.MsgMetadataSuggestRepliesReq, protocol.MetadataSuggestRepliesRequest{SessionID: sessionID}, &out)
	return out.Replies, err
}
