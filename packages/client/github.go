package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// GitHubStatus returns the daemon's own GitHub sign-in.
func (c *Client) GitHubStatus(ctx context.Context) (protocol.GitHubStatus, error) {
	var out protocol.GitHubStatus
	return out, c.Call(ctx, protocol.MsgGitHubStatusReq, nil, &out)
}

// GitHubConnectStart starts a sign-in and returns the code to enter on GitHub. GitHubStatus tells how it ends. An empty clientID uses the daemon's.
func (c *Client) GitHubConnectStart(ctx context.Context, clientID string) (protocol.GitHubDeviceCode, error) {
	var out protocol.GitHubDeviceCode
	return out, c.Call(ctx, protocol.MsgGitHubConnectStartReq, protocol.GitHubConnectStartRequest{ClientID: clientID}, &out)
}

// GitHubConnectCancel ends a sign-in that still waits for the user.
func (c *Client) GitHubConnectCancel(ctx context.Context) error {
	return c.Call(ctx, protocol.MsgGitHubConnectCancelReq, nil, nil)
}

// GitHubDisconnect deletes the daemon's GitHub token. The app keeps its place on the user's GitHub settings page.
func (c *Client) GitHubDisconnect(ctx context.Context) error {
	return c.Call(ctx, protocol.MsgGitHubDisconnectReq, nil, nil)
}

// GitHubRepos lists the repositories that the user the daemon is signed in as can reach.
func (c *Client) GitHubRepos(ctx context.Context, req protocol.GitHubRepoListRequest) (protocol.GitHubRepoListResponse, error) {
	var out protocol.GitHubRepoListResponse
	return out, c.Call(ctx, protocol.MsgGitHubRepoListReq, req, &out)
}

// ImportProject makes a repository a project in a folder of the daemon's choice. ctx has to allow for protocol.GitCloneTimeout.
func (c *Client) ImportProject(ctx context.Context, req protocol.ProjectImportRequest) (protocol.ProjectImportResponse, error) {
	var out protocol.ProjectImportResponse
	return out, c.Call(ctx, protocol.MsgProjectImportReq, req, &out)
}

// SyncProject has a connected host import the repository of a project. ctx has to allow for protocol.GitCloneTimeout.
func (c *Client) SyncProject(ctx context.Context, req protocol.ProjectSyncRequest) (protocol.ProjectSyncResponse, error) {
	var out protocol.ProjectSyncResponse
	return out, c.Call(ctx, protocol.MsgProjectSyncReq, req, &out)
}
