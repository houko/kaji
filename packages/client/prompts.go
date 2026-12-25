package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListPrompts lists the saved prompts a workspace can use (its repository's, the daemon's and the built-in ones), or without a workspace the daemon's and built-in ones.
func (c *Client) ListPrompts(ctx context.Context, workspaceID string) (protocol.PromptListResponse, error) {
	var out protocol.PromptListResponse
	err := c.Call(ctx, protocol.MsgPromptListReq, protocol.PromptListRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// UpsertPrompt saves a prompt in the daemon's library; saving a built-in prompt's name stores an edited copy that shadows it.
func (c *Client) UpsertPrompt(ctx context.Context, p protocol.SavedPrompt) (protocol.SavedPrompt, error) {
	var out protocol.PromptUpsertResponse
	err := c.Call(ctx, protocol.MsgPromptUpsertReq, protocol.PromptUpsertRequest{Prompt: p}, &out)
	return out.Prompt, err
}

// DeletePrompt deletes the daemon library's prompt name, resetting an edited built-in prompt.
func (c *Client) DeletePrompt(ctx context.Context, name string) error {
	return c.Call(ctx, protocol.MsgPromptDeleteReq, protocol.PromptDeleteRequest{Name: name}, nil)
}

// RenderPrompt renders a saved prompt for a workspace without sending it.
func (c *Client) RenderPrompt(ctx context.Context, req protocol.PromptRenderRequest) (protocol.PromptRenderResponse, error) {
	var out protocol.PromptRenderResponse
	err := c.Call(ctx, protocol.MsgPromptRenderReq, req, &out)
	return out, err
}

// RunPrompt renders a saved prompt and sends it to a session, or starts a new session with it.
func (c *Client) RunPrompt(ctx context.Context, req protocol.PromptRunRequest) (protocol.PromptRunResponse, error) {
	var out protocol.PromptRunResponse
	err := c.Call(ctx, protocol.MsgPromptRunReq, req, &out)
	return out, err
}
