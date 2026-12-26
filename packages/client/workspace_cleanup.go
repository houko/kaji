package client

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PreviewWorkspaceCleanup lists every worktree workspace with its cleanup evidence and what a run would do now; an empty projectID covers all projects.
func (c *Client) PreviewWorkspaceCleanup(ctx context.Context, projectID string) (protocol.WorkspaceCleanupPreview, error) {
	var out protocol.WorkspaceCleanupPreview
	err := c.Call(ctx, protocol.MsgWorkspaceCleanupPreviewReq, protocol.WorkspaceCleanupPreviewRequest{ProjectID: projectID}, &out)
	return out, err
}

// RunWorkspaceCleanup runs the cleanup rules now, or cleans up the listed workspaces (force deletes them despite local work), and returns the run's receipt.
func (c *Client) RunWorkspaceCleanup(ctx context.Context, req protocol.WorkspaceCleanupRunRequest) (protocol.WorkspaceCleanupRun, error) {
	var out protocol.WorkspaceCleanupRun
	err := c.Call(ctx, protocol.MsgWorkspaceCleanupRunReq, req, &out)
	return out, err
}

// CollectGarbage removes what Kaji left on the daemon's disk and nothing needs any more, or with dryRun only says what would go.
func (c *Client) CollectGarbage(ctx context.Context, dryRun bool) (protocol.GCReport, error) {
	var out protocol.GCReport
	err := c.Call(ctx, protocol.MsgGCRunReq, protocol.GCRunRequest{DryRun: dryRun}, &out)
	return out, err
}

// WorkspaceCleanupReport returns the latest cleanup runs and when the next daily run is due.
func (c *Client) WorkspaceCleanupReport(ctx context.Context) (protocol.WorkspaceCleanupReport, error) {
	var out protocol.WorkspaceCleanupReport
	err := c.Call(ctx, protocol.MsgWorkspaceCleanupReportReq, nil, &out)
	return out, err
}

// DeleteKeptBranches force-deletes branches a cleanup kept because git did not consider them merged.
func (c *Client) DeleteKeptBranches(ctx context.Context, branches []protocol.WorkspaceCleanupBranchRef) (protocol.WorkspaceCleanupDeleteBranchesResponse, error) {
	var out protocol.WorkspaceCleanupDeleteBranchesResponse
	err := c.Call(ctx, protocol.MsgWorkspaceCleanupDeleteBranchesReq, protocol.WorkspaceCleanupDeleteBranchesRequest{Branches: branches}, &out)
	return out, err
}

// ScanWorkspaceSpace measures worktree disk usage; onProgress, when set, receives each worktree as it finishes. The request's ScanID is filled in when empty.
func (c *Client) ScanWorkspaceSpace(ctx context.Context, req protocol.WorkspaceSpaceScanRequest, onProgress func(protocol.WorkspaceSpaceProgress)) (protocol.WorkspaceSpaceScanResult, error) {
	if req.ScanID == "" {
		req.ScanID = "space-" + uuid.NewString()[:8]
	}
	if onProgress != nil {
		c.mu.Lock()
		if c.spaceScans == nil {
			c.spaceScans = map[string]func(protocol.WorkspaceSpaceProgress){}
		}
		c.spaceScans[req.ScanID] = onProgress
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.spaceScans, req.ScanID)
			c.mu.Unlock()
		}()
	}
	var out protocol.WorkspaceSpaceScanResult
	err := c.Call(ctx, protocol.MsgWorkspaceSpaceScanReq, req, &out)
	return out, err
}

func (c *Client) dispatchSpaceProgress(sm protocol.SessionMessage) {
	var ev protocol.WorkspaceSpaceProgress
	if json.Unmarshal(sm.Data, &ev) != nil {
		return
	}
	c.mu.RLock()
	fn := c.spaceScans[ev.ScanID]
	c.mu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}
