package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RunWorkspaceSetup approves blocked repository lifecycle commands and runs, or re-runs, a workspace's worktree setup.
func (c *Client) RunWorkspaceSetup(ctx context.Context, workspaceID string) (protocol.WorkspaceSetupRunResponse, error) {
	var out protocol.WorkspaceSetupRunResponse
	err := c.Call(ctx, protocol.MsgWorkspaceSetupRunReq, protocol.WorkspaceSetupRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// WorkspaceSetupStatus returns the latest setup snapshot of a workspace (nil Snapshot when setup never ran).
func (c *Client) WorkspaceSetupStatus(ctx context.Context, workspaceID string) (protocol.WorkspaceSetupStatusResponse, error) {
	var out protocol.WorkspaceSetupStatusResponse
	err := c.Call(ctx, protocol.MsgWorkspaceSetupStatusReq, protocol.WorkspaceSetupRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// InspectWorkspaceRecovery reports whether an archived or missing workspace can be unarchived or restored.
func (c *Client) InspectWorkspaceRecovery(ctx context.Context, workspaceID string) (protocol.WorkspaceRecoveryState, error) {
	var out protocol.WorkspaceRecoveryState
	err := c.Call(ctx, protocol.MsgWorkspaceRecoveryInspectReq, protocol.WorkspaceRecoveryRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// InspectWorkspaceArchive reports the gitignored files that archiving a worktree workspace with removal would lose, so a confirmation can name them.
func (c *Client) InspectWorkspaceArchive(ctx context.Context, workspaceID string) (protocol.WorkspaceArchiveInspection, error) {
	var out protocol.WorkspaceArchiveInspection
	err := c.Call(ctx, protocol.MsgWorkspaceArchiveInspectReq, protocol.WorkspaceArchiveInspectRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}

// RestoreWorkspace recreates a missing worktree when needed and unarchives the workspace with its sessions.
func (c *Client) RestoreWorkspace(ctx context.Context, workspaceID string) (protocol.WorkspaceRecoveryRestoreResponse, error) {
	var out protocol.WorkspaceRecoveryRestoreResponse
	err := c.Call(ctx, protocol.MsgWorkspaceRecoveryRestoreReq, protocol.WorkspaceRecoveryRequest{WorkspaceID: workspaceID}, &out)
	return out, err
}
