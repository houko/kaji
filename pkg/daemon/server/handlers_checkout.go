//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/protocol"
)

// handleCheckoutOpsRPC serves the checkout operations ported from Paseo's checkout session (merge to/from base, rename and validate branch, commit diffs, live diff subscriptions, PR auto-merge, CI check details, PR timeline, workspace base branch).
func (d *Daemon) handleCheckoutOpsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgCheckoutMergeToBaseReq:
		var req protocol.MergeToBaseRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutMergeToBaseResp, sm.RequestID, nil, err)
			return true
		}
		if strings.TrimSpace(req.BaseRef) == "" {
			req.BaseRef = d.storedBaseRef(req.Cwd)
		}
		opCwd, err := d.git.MergeToBase(ctx, req)
		resp := checkoutOpResponse(req.Cwd, err)
		resp.OperationCwd = opCwd
		if err == nil {
			d.notifyCheckoutMutation(req.Cwd)
			if opCwd != "" && absRoot(opCwd) != absRoot(req.Cwd) {
				d.notifyCheckoutMutation(opCwd)
			}
		}
		d.sendSessionReply(client, protocol.MsgCheckoutMergeToBaseResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgCheckoutMergeFromBaseReq:
		var req protocol.MergeFromBaseRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutMergeFromBaseResp, sm.RequestID, nil, err)
			return true
		}
		if strings.TrimSpace(req.BaseRef) == "" {
			req.BaseRef = d.storedBaseRef(req.Cwd)
		}
		err := d.git.MergeFromBase(ctx, req)
		if err == nil {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutMergeFromBaseResp, sm.RequestID, checkoutOpResponse(req.Cwd, err), nil)
		return true

	case protocol.MsgCheckoutRenameBranchReq:
		var req protocol.RenameBranchRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutRenameBranchResp, sm.RequestID, nil, err)
			return true
		}
		branch, err := d.git.RenameBranch(ctx, req.Cwd, strings.TrimSpace(req.Branch))
		resp := checkoutOpResponse(req.Cwd, err)
		resp.CurrentBranch = branch
		if err == nil {
			d.syncWorkspaceBranch(req.Cwd, branch)
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutRenameBranchResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgValidateBranchReq:
		var req protocol.ValidateBranchRequest
		_ = json.Unmarshal(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgValidateBranchResp, sm.RequestID, d.git.ValidateBranch(ctx, req.Cwd, req.BranchName), nil)
		return true

	case protocol.MsgCheckoutCommitDiffReq, protocol.MsgCheckoutCommitFileDiffReq:
		var req protocol.CommitDiffRequest
		_ = json.Unmarshal(sm.Data, &req)
		respType := protocol.MsgCheckoutCommitDiffResp
		if sm.Type == protocol.MsgCheckoutCommitFileDiffReq {
			respType = protocol.MsgCheckoutCommitFileDiffResp
			if strings.TrimSpace(req.Path) == "" {
				d.sendSessionReply(client, respType, sm.RequestID, nil, errors.New("path is required"))
				return true
			}
		}
		resp, err := d.git.CommitDiff(ctx, req.Cwd, req.Sha, req.Path)
		d.sendSessionReply(client, respType, sm.RequestID, resp, err)
		return true

	case protocol.MsgCheckoutDiffSubscribeReq:
		var req protocol.CheckoutDiffSubscribeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutDiffSubscribeResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.subscribeCheckoutDiff(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgCheckoutDiffSubscribeResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgCheckoutDiffUnsubscribeReq:
		var req struct {
			SubscriptionID string `json:"subscriptionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		removed := d.unsubscribeCheckoutDiff(client, req.SubscriptionID)
		d.sendSessionReply(client, protocol.MsgCheckoutDiffUnsubscribeResp, sm.RequestID, map[string]bool{"removed": removed}, nil)
		return true

	case protocol.MsgCheckoutSetAutoMergeReq:
		var req protocol.SetAutoMergeRequest
		_ = json.Unmarshal(sm.Data, &req)
		err := d.git.SetPRAutoMerge(ctx, req.Cwd, req.Number, req.Enabled, req.MergeMethod)
		if err == nil {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutSetAutoMergeResp, sm.RequestID, protocol.SetAutoMergeResponse{Cwd: req.Cwd, Enabled: req.Enabled}, err)
		return true

	case protocol.MsgCheckoutCheckDetailsReq:
		var req protocol.CheckDetailsRequest
		_ = json.Unmarshal(sm.Data, &req)
		details, err := d.git.CheckDetails(ctx, req)
		d.sendSessionReply(client, protocol.MsgCheckoutCheckDetailsResp, sm.RequestID, details, err)
		return true

	case protocol.MsgPullRequestTimelineReq:
		var req protocol.PullRequestTimelineRequest
		_ = json.Unmarshal(sm.Data, &req)
		tl, err := d.git.PRTimeline(ctx, req.Cwd, req.Number)
		items := make([]protocol.PullRequestTimelineItem, 0, len(tl.Items))
		for _, it := range tl.Items {
			items = append(items, protocol.PullRequestTimelineItem{Kind: it.Kind, Author: it.Author, State: it.ReviewState, Body: it.Body, URL: it.URL, CreatedAt: it.CreatedAt})
		}
		d.sendSessionReply(client, protocol.MsgPullRequestTimelineResp, sm.RequestID, protocol.PullRequestTimelineResponse{Cwd: req.Cwd, Number: req.Number, Items: items}, err)
		return true

	case protocol.MsgWorkspaceSetBaseBranchReq:
		var req protocol.WorkspaceSetBaseBranchRequest
		_ = json.Unmarshal(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgWorkspaceSetBaseBranchResp, sm.RequestID, d.setWorkspaceBaseBranch(ctx, req), nil)
		return true
	}
	return false
}

func checkoutOpResponse(cwd string, err error) protocol.CheckoutOpResponse {
	return protocol.CheckoutOpResponse{Cwd: cwd, Success: err == nil, Error: git.ToCheckoutError(err)}
}

// notifyCheckoutMutation pushes fresh checkout status and diffs after a git mutation, without waiting for the file watcher.
func (d *Daemon) notifyCheckoutMutation(cwd string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st := d.git.Status(ctx, cwd, "")
		d.broadcastSessionEvent(protocol.MsgCheckoutStatusEvent, map[string]any{"cwd": cwd, "status": st})
		d.refreshCheckoutDiffs(absRoot(cwd))
	}()
}

// storedBaseRef returns the base branch recorded on the workspace whose checkout is cwd, so a merge request without a base targets the workspace's base rather than the repository default (Paseo's resolveBaseRefForCwd prefers the stored base ref the same way).
func (d *Daemon) storedBaseRef(cwd string) string {
	list, err := d.store.ListWorkspaces(false)
	if err != nil {
		return ""
	}
	root := absRoot(cwd)
	for _, ws := range list {
		if absRoot(ws.Cwd) == root && strings.TrimSpace(ws.BaseBranch) != "" {
			return ws.BaseBranch
		}
	}
	return ""
}

// syncWorkspaceBranch records a renamed branch on the workspaces whose checkout is cwd.
func (d *Daemon) syncWorkspaceBranch(cwd, branch string) {
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return
	}
	for _, ws := range list {
		if absRoot(ws.Cwd) != absRoot(cwd) || ws.Branch == branch {
			continue
		}
		ws.Branch = branch
		if saved, err := d.store.SaveWorkspace(ws); err == nil {
			d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
		}
	}
}

func (d *Daemon) setWorkspaceBaseBranch(ctx context.Context, req protocol.WorkspaceSetBaseBranchRequest) protocol.WorkspaceSetBaseBranchResponse {
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err != nil || !ok {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "workspace not found"}
	}
	ref := strings.TrimSpace(req.BaseRef)
	if ref == "" {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "base branch is required", Workspace: ws}
	}
	check := d.git.ValidateBranch(ctx, ws.Cwd, ref)
	if check.Error != "" {
		return protocol.WorkspaceSetBaseBranchResponse{Error: check.Error, Workspace: ws}
	}
	if !check.Exists {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "branch not found: " + ref, Workspace: ws}
	}
	ws.BaseBranch = check.ResolvedRef
	saved, err := d.store.SaveWorkspace(ws)
	if err != nil {
		return protocol.WorkspaceSetBaseBranchResponse{Error: err.Error(), Workspace: ws}
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return protocol.WorkspaceSetBaseBranchResponse{Accepted: true, BaseRef: saved.BaseBranch, Workspace: saved}
}

// archiveWorkspaceOptions controls archiveWorkspaceScope.
type archiveWorkspaceOptions struct {
	RemoveWorktree    bool
	Force             bool
	AutoArchivedPRURL string
}

// archiveWorkspaceScope archives a workspace the way Paseo's archiveByScope does: it aborts and archives the workspace's agents, kills its terminals, stops its scripts, optionally removes its worktree, and records the workspace as archived.
func (d *Daemon) archiveWorkspaceScope(ctx context.Context, ws protocol.Workspace, opts archiveWorkspaceOptions) (protocol.Workspace, error) {
	if d.agents != nil {
		for _, ag := range d.agents.List(ws.ID, false) {
			if ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing {
				_ = d.agents.Abort(ag.ID)
			}
			_, _ = d.agents.Archive(ag.ID, true)
		}
	}
	if d.terminals != nil {
		for _, t := range d.terminals.List(ws.ID) {
			_ = d.terminals.Kill(t.ID)
		}
	}
	if d.scripts != nil {
		for _, st := range d.scripts.ListStatuses(ws.ID, ws.Cwd) {
			if st.Running {
				_ = d.scripts.Stop(ws.ID, st.ScriptID)
			}
		}
	}
	if opts.RemoveWorktree && ws.Kind == protocol.WorkspaceKindWorktree {
		if proj, ok, _ := d.store.GetProject(ws.ProjectID); ok {
			if err := d.git.RemoveWorktree(ctx, proj.Path, ws.Cwd, opts.Force); err != nil {
				return ws, err
			}
		}
	}
	now := time.Now().UTC()
	ws.Archived = true
	ws.ArchivedAt = &now
	if opts.AutoArchivedPRURL != "" {
		ws.AutoArchivedPRURL = opts.AutoArchivedPRURL
	}
	saved, err := d.store.SaveWorkspace(ws)
	if err != nil {
		return ws, err
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return saved, nil
}

// autoArchiveIfSafe ports Paseo's archive-if-safe: re-read the checkout, require the merged PR's head to be the local HEAD with a clean, synced Kaji worktree, skip workspaces already auto-archived for this PR, then archive the whole workspace scope including its worktree.
func (d *Daemon) autoArchiveIfSafe(cwd string, prURL string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fresh := d.git.Status(ctx, cwd, "")
	pr := fresh.PullRequest
	if pr == nil || strings.ToLower(pr.State) != "merged" || pr.URL != prURL {
		return
	}
	if fresh.HeadSHA == "" || pr.HeadSHA == "" || fresh.HeadSHA != pr.HeadSHA {
		return
	}
	if fresh.Dirty || fresh.Ahead != 0 || fresh.Behind != 0 {
		return
	}
	list, err := d.store.ListWorkspaces(false)
	if err != nil {
		return
	}
	root := filepath.Clean(absRoot(cwd))
	for _, ws := range list {
		if ws.Archived || ws.Kind != protocol.WorkspaceKindWorktree || absRoot(ws.Cwd) != root {
			continue
		}
		if ws.AutoArchivedPRURL == pr.URL {
			continue
		}
		_, _ = d.archiveWorkspaceScope(ctx, ws, archiveWorkspaceOptions{RemoveWorktree: true, AutoArchivedPRURL: pr.URL})
	}
}

// autoArchivePollRoots lists the checkouts the watcher re-reads every prPollInterval while auto-archive is on: every active worktree workspace plus every checkout with a latched open PR. Worktree checkouts must be polled even before a PR is latched, because their .git is a file, so the watcher sees no ref changes there and a PR opened or merged on the forge would otherwise never be observed.
func (d *Daemon) autoArchivePollRoots() []string {
	if !d.cfgMgr.Config().AutoArchiveMerge {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	d.prLatchMu.Lock()
	for cwd := range d.openPRLatch {
		add(cwd)
	}
	d.prLatchMu.Unlock()
	if list, err := d.store.ListWorkspaces(false); err == nil {
		for _, ws := range list {
			if !ws.Archived && ws.Kind == protocol.WorkspaceKindWorktree {
				add(absRoot(ws.Cwd))
			}
		}
	}
	return out
}
