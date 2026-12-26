//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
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
		if req.BaseRef = d.baseRefFor(req.Cwd, req.BaseRef); req.BaseRef == "" {
			req.BaseRef = d.git.DefaultBranch(ctx, req.Cwd)
		}
		opCwd, err := d.git.MergeToBase(ctx, req)
		resp := checkoutOpResponse(req.Cwd, err)
		resp.OperationCwd = opCwd
		if err == nil {
			resp.BaseBranch, _ = git.MergeTargetBranch(req.BaseRef)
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
		req.BaseRef = d.baseRefFor(req.Cwd, req.BaseRef)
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

	case protocol.MsgCheckoutFetchUpstreamReq:
		var req protocol.CheckoutFetchUpstreamRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.git.FetchUpstream(ctx, req.Cwd)
		if resp.Moved {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutFetchUpstreamResp, sm.RequestID, resp, err)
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
		resp, err := d.git.CommitDiff(ctx, req.Cwd, req.Sha, req.Path, req.OldPath)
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
		d.sendSessionReply(client, protocol.MsgCheckoutDiffUnsubscribeResp, sm.RequestID, rawJSONBool(rawJSONRemovedTrue, rawJSONRemovedFalse, removed), nil)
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
		items, err := d.git.PRTimeline(ctx, req.Cwd, req.Number)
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
	d.files.InvalidateGitStatus(cwd)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if st, err := d.git.ReadStatus(ctx, cwd, d.storedBaseRef(cwd)); err == nil {
			d.broadcastSessionEvent(protocol.MsgCheckoutStatusEvent, map[string]any{"cwd": cwd, "status": st})
		}
		d.refreshCheckoutDiffs(absRoot(cwd))
	}()
}

// baseRefFor is the base branch a request on cwd means: the one it names, else the one of its workspace, or "" for the repository's default.
func (d *Daemon) baseRefFor(cwd, named string) string {
	if named = strings.TrimSpace(named); named != "" {
		return named
	}
	return d.storedBaseRef(cwd)
}

// absRootFast avoids filepath.Abs (and its os.Getwd syscall) when p is already absolute.
func absRootFast(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return absRoot(p)
}

// isStrictPathAncestor reports whether ancestor is a strict parent directory of child (both clean absolute paths).
func isStrictPathAncestor(ancestor, child string) bool {
	if len(ancestor) >= len(child) || !strings.HasPrefix(child, ancestor) {
		return false
	}
	if ancestor[len(ancestor)-1] == filepath.Separator {
		return true
	}
	return child[len(ancestor)] == filepath.Separator
}

// storedBaseRef returns the base branch recorded on the workspace whose checkout holds cwd, so a merge request without a base targets the workspace's base rather than the repository default (Paseo's resolveBaseRefForCwd prefers the stored base ref the same way).
func (d *Daemon) storedBaseRef(cwd string) string {
	target := absRootFast(cwd)
	if base, ok, err := d.store.ExactActiveWorkspaceBaseBranch(target); err == nil && ok {
		return base
	}
	// Fallback: check normalized roots and strict ancestor workspaces without cloning protocol.Workspace structs.
	var exact string
	var bases map[string]string
	err := d.store.VisitActiveWorkspaceBases(func(wsCwd, base string) bool {
		root := absRootFast(wsCwd)
		if root == target {
			exact = base
			return false
		}
		if isStrictPathAncestor(root, target) {
			if bases == nil {
				bases = make(map[string]string, 2)
			}
			if bases[root] == "" {
				bases[root] = base
			}
		}
		return true
	})
	if err != nil {
		return ""
	}
	if exact != "" {
		return exact
	}
	if len(bases) == 0 {
		return ""
	}
	// Walk up from target, stopping at a .git boundary so a workspace above the checkout's root is ignored.
	for dir := target; ; dir = filepath.Dir(dir) {
		if base := bases[dir]; base != "" {
			return base
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// syncWorkspaceBranch records a renamed branch on the workspaces whose checkout is cwd.
func (d *Daemon) syncWorkspaceBranch(cwd, branch string) {
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return
	}
	target := absRoot(cwd)
	for _, ws := range list {
		if absRoot(ws.Cwd) != target || ws.Branch == branch {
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
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.BaseBranch = check.ResolvedRef })
	if err != nil {
		return protocol.WorkspaceSetBaseBranchResponse{Error: err.Error(), Workspace: ws}
	}
	return protocol.WorkspaceSetBaseBranchResponse{Accepted: true, BaseRef: saved.BaseBranch, Workspace: saved}
}

// autoArchiveIfSafe ports Paseo's archive-if-safe: re-read the checkout, require the merged PR's head to be the local HEAD with a clean, synced Kaji worktree, skip workspaces already auto-archived for this PR, then archive the whole workspace scope including its worktree. A workspace that the cleanup rules protect, as one where a session or a terminal still works or one the user pinned, is left to the daily cleanup.
func (d *Daemon) autoArchiveIfSafe(cwd string, prURL string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fresh := d.git.Status(ctx, cwd, "")
	pr := fresh.PullRequest
	if pr == nil || strings.ToLower(pr.State) != "merged" || pr.URL != prURL {
		return
	}
	// Once its sessions are archived, nothing polls the pull request any more.
	d.cr.noteMerged(prURL)
	if fresh.HeadSHA == "" || pr.HeadSHA == "" || fresh.HeadSHA != pr.HeadSHA {
		return
	}
	if fresh.Dirty || fresh.Ahead != 0 || fresh.Behind != 0 {
		return
	}
	cc, err := d.loadCleanupContext()
	if err != nil {
		return
	}
	root := filepath.Clean(absRoot(cwd))
	for _, ws := range cc.active {
		if ws.Kind != protocol.WorkspaceKindWorktree || absRoot(ws.Cwd) != root {
			continue
		}
		if ws.AutoArchivedPRURL == pr.URL || !d.workspaceMergedRuleOn(ws) {
			continue
		}
		ws.CheckoutStatus = &fresh
		if _, v, _ := d.evaluateWorkspace(ctx, cc, ws, cleanupMode{merged: true}, time.Now().UTC()); v.reason != protocol.CleanupReasonMerged || v.action != protocol.CleanupDelete {
			d.logger().Info("workspace of a merged pull request left to the daily cleanup", "workspace", ws.ID, "pr", pr.URL, "keep", v.keep)
			continue
		}
		ws.AutoArchivedPRURL = pr.URL
		if _, err := d.archiveWorkspace(ws, true, false); err != nil {
			// Typically local files at risk (an edited .env): the workspace stays active for the user to decide.
			d.logger().Info("auto-archive on merge skipped", "workspace", ws.ID, "pr", pr.URL, "reason", err.Error())
		}
	}
}

// autoArchivePollRoots lists the checkouts the watcher re-reads every prPollInterval while auto-archive is on: every active worktree workspace plus every checkout with a latched open PR. Worktree checkouts must be polled even before a PR is latched, because their .git is a file, so the watcher sees no ref changes there and a PR opened or merged on the forge would otherwise never be observed.
func (d *Daemon) autoArchivePollRoots() []string {
	if !d.mergedCleanupRuleOn() {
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
