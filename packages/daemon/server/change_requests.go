//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/power"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/session/prwatch"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// changeRequestRuntime owns background PR polling for workspaces (PR badges and auto-archive on merge), the session PR watches, and the change requests linked to sessions from their output, all sharing one per-host poller.
type changeRequestRuntime struct {
	d       *Daemon
	poller  *git.ChangeRequestPoller
	watches *prwatch.Watches
	// triggers fires schedules whose PR trigger watches a change request.
	triggers *prwatch.Triggers
	interval time.Duration

	watchesMu sync.Mutex

	mu       sync.Mutex
	observed map[string]time.Duration // workspace poll key -> interval it is observed with
	lastPR   map[string]string        // workspace id -> fingerprint of the last PR read
	stop     chan struct{}
	done     chan struct{}
	unsubAg  func()

	// refsMu serializes the read-modify-write of session PR refs, so a status read and a link from a finished turn never overwrite each other's fields.
	refsMu sync.Mutex
}

func (d *Daemon) newChangeRequestRuntime(interval time.Duration) *changeRequestRuntime {
	poller := git.NewChangeRequestPoller()
	if interval > 0 {
		poller.Interval = interval
		if interval < poller.Tick {
			poller.Tick = interval
		}
	} else {
		// Forge reads back off on battery; a test's interval override stays exact.
		poller.Stretch = power.StretchInterval
	}
	rt := &changeRequestRuntime{
		d:        d,
		poller:   poller,
		interval: poller.Interval,
		observed: make(map[string]time.Duration),
		lastPR:   make(map[string]string),
	}
	rt.watches = prwatch.New(prwatch.Deps{
		HomeDir: d.cfgMgr.HomeDir(),
		Poller:  poller,
		Read:    d.git.ReadChangeRequest,
		IsActive: func(sessionID string) bool {
			snap, ok := d.sessions.Get(sessionID)
			return ok && !snap.Archived && snap.Status != protocol.SessionStatusClosed
		},
		Deliver: func(sessionID, text string) error {
			_, err := d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text})
			return err
		},
		Checks: prwatch.Checks{
			Enabled: func() bool { return d.cfgMgr.Config().SendFailedChecks },
			Ready:   d.sessions.ReadyForChecks,
			Send:    d.sessions.SendFailedChecks,
			GiveUp:  d.sessions.NoteChecksGivenUp,
		},
		OnStatus: func(url string, st protocol.ChangeRequestStatus, err error) { rt.applyPRRefStatus(url, st, err) },
		Logf:     log.Printf,
		OnChange: rt.broadcastWatches,
	})
	rt.triggers = prwatch.NewTriggers(prwatch.TriggerDeps{
		Poller: poller,
		Read:   d.git.ReadChangeRequest,
		Load:   d.store.SchedulePRTriggerState,
		Save:   d.store.SaveSchedulePRTriggerState,
		Delete: d.store.DeleteSchedulePRTriggerState,
		Fire: func(scheduleID string, ev protocol.ScheduleRunTrigger) {
			// Starting a run can take a while; the poller keeps reading other change requests meanwhile.
			go func() {
				if _, err := d.schedules.Trigger(scheduleID, ev); err != nil {
					log.Printf("schedule %s PR trigger: %v", scheduleID, err)
				}
			}()
		},
		Logf: log.Printf,
	})
	return rt
}

// broadcastWatches tells clients the current PR watches, so the inbox knows which workspaces an automation still works on. watchesMu keeps concurrent broadcasts in order, the last one listing the latest state.
func (rt *changeRequestRuntime) broadcastWatches() {
	rt.watchesMu.Lock()
	defer rt.watchesMu.Unlock()
	list := rt.watches.List("")
	if list == nil {
		list = []protocol.ChangeRequestWatch{}
	}
	rt.d.broadcastSessionEvent(protocol.MsgChangeRequestWatchesEvent, list)
}

func (rt *changeRequestRuntime) start() {
	if err := rt.watches.Start(); err != nil {
		log.Printf("change request watches could not recover: %v", err)
	}
	rt.unsubAg = rt.d.sessions.Subscribe("change-request-watches", session.Listener{
		OnSessionUpdate: func(snap protocol.SessionSnapshot) {
			if snap.Archived || snap.Status == protocol.SessionStatusClosed {
				rt.watches.Archive(snap.ID)
			}
		},
		OnDeleted: func(sessionID string) {
			rt.watches.Archive(sessionID)
			rt.forgetSessionPRRefs(sessionID)
		},
		OnStreamEvent: rt.onSessionStream,
	})
	rt.poller.Start()
	rt.stop = make(chan struct{})
	rt.done = make(chan struct{})
	go func() {
		defer close(rt.done)
		t := time.NewTicker(rt.interval)
		defer t.Stop()
		for {
			rt.syncWorkspaces()
			rt.syncPRRefs()
			select {
			case <-rt.stop:
				return
			case <-t.C:
			}
		}
	}()
}

func (rt *changeRequestRuntime) close() {
	if rt.stop != nil {
		close(rt.stop)
		<-rt.done
		rt.stop = nil
	}
	if rt.unsubAg != nil {
		rt.unsubAg()
	}
	rt.watches.Close()
	rt.triggers.Close()
	rt.poller.Stop()
}

func workspacePollKey(id string) string { return "ws:" + id }

func prFingerprint(pr *protocol.PullRequestInfo) string {
	if pr == nil {
		return ""
	}
	cp := *pr
	cp.UpdatedAt = time.Time{}
	cp.Mergeable = nil
	cp.MergeStateStatus = ""
	cp.AutoMerge = false
	b, _ := json.Marshal(cp)
	return string(b)
}

// syncWorkspaces observes every active git workspace on a feature branch: every interval when it has an open PR, five times less often otherwise so a PR opened outside Kaji is still picked up.
func (rt *changeRequestRuntime) syncWorkspaces() {
	list, err := rt.d.store.ListWorkspaces(false)
	if err != nil {
		return
	}
	want := make(map[string]time.Duration)
	for _, ws := range list {
		if ws.Archived || ws.CheckoutStatus == nil || !ws.CheckoutStatus.IsGitRepo {
			continue
		}
		st := ws.CheckoutStatus
		branch := st.Branch
		if branch == "" || branch == "(detached)" || branch == st.BaseBranch || branch == ws.BaseBranch {
			continue
		}
		interval := 5 * rt.interval
		if st.PullRequest != nil && st.PullRequest.State == "open" {
			interval = rt.interval
		}
		want[ws.ID] = interval
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for key := range rt.observed {
		id := strings.TrimPrefix(key, "ws:")
		if _, ok := want[id]; !ok {
			rt.poller.Unobserve(key, nil)
			delete(rt.observed, key)
			delete(rt.lastPR, id)
		}
	}
	for id, interval := range want {
		key := workspacePollKey(id)
		if cur, ok := rt.observed[key]; ok && cur == interval {
			continue
		}
		if _, seen := rt.lastPR[id]; !seen {
			if ws, ok, _ := rt.d.store.GetWorkspace(id); ok && ws.CheckoutStatus != nil {
				rt.lastPR[id] = prFingerprint(ws.CheckoutStatus.PullRequest)
				// Latch a PR that was already open when the daemon started, so a merge seen by the poller can still auto-archive.
				if ws.CheckoutStatus.PullRequest != nil {
					rt.d.maybeAutoArchiveMergedPR(ws.Cwd, *ws.CheckoutStatus)
				}
			}
		}
		rt.observed[key] = interval
		host := "github.com"
		if ws, ok, _ := rt.d.store.GetWorkspace(id); ok {
			if remote := rt.d.git.RemoteURL(context.Background(), ws.Cwd); remote != "" {
				host = git.RemoteHost(remote)
			}
		}
		wsID := id
		rt.poller.Observe(key, host, interval, func(ctx context.Context) error { return rt.pollWorkspace(ctx, wsID) })
	}
}

// pollWorkspace refreshes one workspace's PR; when it changed, the workspace's checkout status is saved and broadcast, and a merged PR goes through the auto-archive latch.
func (rt *changeRequestRuntime) pollWorkspace(ctx context.Context, id string) error {
	ws, ok, err := rt.d.store.GetWorkspace(id)
	if err != nil || !ok || ws.Archived {
		return err
	}
	pr, err := rt.d.git.PullRequestForCheckout(ctx, ws.Cwd)
	if err != nil {
		return err
	}
	fp := prFingerprint(pr)
	rt.mu.Lock()
	prev, seen := rt.lastPR[id]
	rt.mu.Unlock()
	if seen && prev == fp {
		return nil
	}
	st, err := rt.d.git.ReadStatus(ctx, ws.Cwd, ws.BaseBranch)
	if err != nil {
		// lastPR stays, so the next poll announces the pull request.
		return err
	}
	rt.mu.Lock()
	rt.lastPR[id] = fp
	rt.mu.Unlock()
	st.PullRequest = pr
	// The forge read can take seconds: re-read the record so an archive, trust or rename made meanwhile is not overwritten by the stale copy.
	ws, ok, err = rt.d.store.UpdateWorkspace(id, func(cur *protocol.Workspace) bool {
		if cur.Archived {
			return false
		}
		cur.CheckoutStatus = &st
		return true
	})
	if err != nil || !ok {
		return err
	}
	rt.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, ws)
	rt.d.broadcastSessionEvent(protocol.MsgCheckoutStatusEvent, map[string]any{"cwd": ws.Cwd, "status": st})
	rt.d.maybeAutoArchiveMergedPR(ws.Cwd, st)
	if pr != nil && pr.State == "open" {
		// An open PR polls at the fast interval from now on.
		go rt.syncWorkspaces()
	}
	return nil
}

// createWorkspaceWorktree creates the worktree behind a new workspace in the requested mode and runs setup (worktree-include and onWorktreeCreate hooks) unless the checkout is untrusted.
func (d *Daemon) createWorkspaceWorktree(ctx context.Context, repoRoot string, req protocol.CreateWorkspaceRequest, baseBranch string) (protocol.WorktreeCreateResult, error) {
	wreq := protocol.WorktreeCreateRequest{
		RepoRoot:       repoRoot,
		Branch:         req.BranchName,
		BaseBranch:     baseBranch,
		Action:         req.WorktreeAction,
		RefName:        req.RefName,
		CheckoutSource: req.CheckoutSource,
	}
	if strings.TrimSpace(req.WorktreeSlug) != "" {
		wreq.TargetDir = git.WorktreeDirForSlug(repoRoot, req.WorktreeSlug)
	}
	if req.PRNumber > 0 && req.CheckoutSource == nil {
		// The same path as a checkout source, so a fork's head is gated like one. Without a forge it may be a merge request too.
		wreq.Action, wreq.RefName = protocol.WorktreeActionCheckout, ""
		wreq.CheckoutSource = &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: req.PRNumber}
	}
	if wreq.Branch == "" && wreq.CheckoutSource == nil && wreq.Action != protocol.WorktreeActionCheckout {
		wreq.Branch = git.AutoBranchName(nonEmptyStr(req.Title, req.InitialPrompt))
	}
	if (wreq.Action == "" || wreq.Action == protocol.WorktreeActionBranchOff) && wreq.CheckoutSource == nil && strings.TrimSpace(wreq.RefName) == "" {
		// A plain branch-off goes through the plugin worktree lifecycle (worktree.create.before/after, worktree managers), which also applies worktree-include and the legacy onWorktreeCreate hook.
		wtDir, branch, err := d.createWorktreeWithPlugins(ctx, repoRoot, wreq.Branch, baseBranch, wreq.TargetDir)
		if err != nil {
			return protocol.WorktreeCreateResult{}, err
		}
		return protocol.WorktreeCreateResult{Path: wtDir, Branch: branch, BaseBranch: baseBranch}, nil
	}
	res, err := d.git.CreateWorktreeFromRequest(ctx, wreq)
	if err != nil {
		return res, err
	}
	if res.BaseBranch == "" {
		res.BaseBranch = baseBranch
	}
	if res.UntrustedSource == nil {
		d.runWorktreeSetup(ctx, repoRoot, res.Path, res.Branch, res.BaseBranch)
	}
	return res, nil
}

// runWorktreeSetup copies .worktreeinclude files, links shared directories and runs onWorktreeCreate plugin hooks for a new worktree.
func (d *Daemon) runWorktreeSetup(ctx context.Context, repoRoot, wtDir, branch, baseBranch string) {
	if d.plugins.IsEnabled("worktree-include") {
		_, _ = d.git.ApplyWorktreeInclude(ctx, repoRoot, wtDir)
	}
	d.shareWorktreeDirectories(ctx, repoRoot, wtDir)
	_ = d.plugins.RunHook(ctx, "onWorktreeCreate", wtDir, map[string]any{
		"repoRoot":    repoRoot,
		"worktreeDir": wtDir,
		"branch":      branch,
		"baseBranch":  baseBranch,
	})
}

// workspaceAutomationBlockedError mirrors Paseo's WorkspaceAutomationBlockedError message.
func workspaceAutomationBlockedError(src *protocol.UntrustedWorkspaceSource) error {
	noun := "PR"
	if src.Forge == "gitlab" {
		noun = "MR"
	}
	return fmt.Errorf("scripts are blocked for %s #%d from %s; trust the workspace to allow them", noun, src.Number, src.HeadRepository)
}

// assertWorkspaceAutomationAllowed rejects scripts for a workspace, or any workspace on the same checkout, that came from an untrusted fork PR.
func (d *Daemon) assertWorkspaceAutomationAllowed(workspaceID, cwd string) error {
	list, unreadable, err := d.store.ScanWorkspaces(true)
	if err != nil {
		return err
	}
	for _, ws := range unreadable {
		if (workspaceID != "" && ws.ID == workspaceID) || (cwd != "" && sameCheckout(ws.Cwd, cwd)) {
			return fmt.Errorf("scripts are blocked because the record of workspace %s cannot be read, so Kaji does not know whether it is trusted", ws.ID)
		}
	}
	for _, ws := range list {
		if ws.UntrustedSource == nil {
			continue
		}
		if (workspaceID != "" && ws.ID == workspaceID) || (cwd != "" && sameCheckout(ws.Cwd, cwd)) {
			return workspaceAutomationBlockedError(ws.UntrustedSource)
		}
	}
	// A fork checkout created without a workspace (worktree.create, `kaji worktree create`) or opened later as a plain directory carries its gate in the worktree itself.
	dirs := []string{cwd}
	if workspaceID != "" {
		if ws, ok, _ := d.store.GetWorkspace(workspaceID); ok {
			dirs = append(dirs, ws.Cwd)
		}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if src := d.git.CheckoutUntrustedSource(context.Background(), dir); src != nil {
			return workspaceAutomationBlockedError(src)
		}
	}
	return nil
}

func sameCheckout(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return ra == rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// trustWorkspace clears the untrusted gate of a workspace (and of every workspace on the same checkout) and runs the setup it skipped.
func (d *Daemon) trustWorkspace(ctx context.Context, workspaceID string) (protocol.Workspace, error) {
	target, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if !ok {
		return protocol.Workspace{}, fmt.Errorf("workspace %q not found", workspaceID)
	}
	marker := d.git.CheckoutUntrustedSource(ctx, target.Cwd)
	if target.UntrustedSource == nil && marker == nil {
		return target, nil
	}
	if marker != nil {
		// Clear the checkout's own record first, so a failure leaves every workspace still gated and the trust can be retried.
		if err := d.git.SetCheckoutUntrustedSource(ctx, target.Cwd, nil); err != nil {
			return protocol.Workspace{}, err
		}
	}
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return protocol.Workspace{}, err
	}
	out := target
	for _, ws := range list {
		if ws.UntrustedSource == nil || (ws.ID != workspaceID && !sameCheckout(ws.Cwd, target.Cwd)) {
			continue
		}
		ws.UntrustedSource = nil
		saved, err := d.store.SaveWorkspace(ws)
		if err != nil {
			return protocol.Workspace{}, err
		}
		d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
		if saved.ID == workspaceID {
			out = saved
		}
	}
	if target.Kind == protocol.WorkspaceKindWorktree && target.OriginalWorkDir != "" {
		d.runWorktreeSetup(ctx, target.OriginalWorkDir, target.Cwd, target.Branch, target.BaseBranch)
	}
	if out.Kind == protocol.WorkspaceKindWorktree && !out.Archived {
		// Start the repository setup that creation skipped for the untrusted checkout (or publish its approval prompt).
		go d.startCreatedWorktreeSetup(out)
	}
	return out, nil
}

// archiveWorktree removes a worktree directory (keeping its branch) and archives the workspaces that pointed at it. A refusal over local files at risk is a result with ErrorCode set, so clients get the files as data.
func (d *Daemon) archiveWorktree(ctx context.Context, req protocol.WorktreeArchiveRequest) (protocol.WorktreeArchiveResult, error) {
	res, err := d.git.ArchiveWorktree(ctx, req.RepoRoot, req.Name, req.Force)
	var atRisk *protocol.AtRiskLocalFilesError
	if errors.As(err, &atRisk) {
		res.ErrorCode = protocol.ArchiveErrAtRiskLocalFiles
		res.LocalFiles = &atRisk.Files
		return res, nil
	}
	if err != nil {
		return res, err
	}
	list, err := d.store.ListWorkspaces(false)
	if err != nil {
		return res, nil
	}
	for _, ws := range list {
		if ws.Archived || !sameCheckoutPath(ws.Cwd, res.Path) {
			continue
		}
		now := time.Now().UTC()
		ws.Archived = true
		ws.ArchivedAt = &now
		ws.SnoozedUntil = nil
		if saved, err := d.store.SaveWorkspace(ws); err == nil {
			res.ArchivedWorkspaces = append(res.ArchivedWorkspaces, saved.ID)
			d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
		}
	}
	return res, nil
}

// sameCheckoutPath compares a stored workspace path with a worktree path that may no longer exist on disk, resolving symlinks in the parent directories (such as macOS's /var -> /private/var).
func sameCheckoutPath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		if dir, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(dir, filepath.Base(p))
		}
		return filepath.Clean(p)
	}
	return resolve(a) == resolve(b)
}

// handleChangeRequestSessionRPC implements PR checkout trust, PR timelines, session PR watches and worktree archive RPCs.
func (d *Daemon) handleChangeRequestSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceTrustReq:
		var req struct {
			WorkspaceID string `json:"workspaceId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		ws, err := d.trustWorkspace(ctx, req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceTrustResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgForgePRTimelineReq:
		var req struct {
			Cwd    string `json:"cwd"`
			Number int    `json:"number"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		tl, err := d.git.PRActivity(ctx, req.Cwd, req.Number)
		d.sendSessionReply(client, protocol.MsgForgePRTimelineResp, sm.RequestID, tl, err)
		return true

	case protocol.MsgChangeRequestSubscribeReq:
		var req protocol.ChangeRequestWatchRequest
		_ = json.Unmarshal(sm.Data, &req)
		if d.cr == nil {
			d.sendSessionReply(client, protocol.MsgChangeRequestSubscribeResp, sm.RequestID, nil, errors.New("change request watches are unavailable"))
			return true
		}
		sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		res, err := d.cr.watches.Subscribe(sctx, req.SessionID, req.URL)
		cancel()
		d.sendSessionReply(client, protocol.MsgChangeRequestSubscribeResp, sm.RequestID, res, err)
		return true

	case protocol.MsgChangeRequestUnsubReq:
		var req protocol.ChangeRequestWatchRequest
		_ = json.Unmarshal(sm.Data, &req)
		if d.cr == nil {
			d.sendSessionReply(client, protocol.MsgChangeRequestUnsubResp, sm.RequestID, nil, errors.New("change request watches are unavailable"))
			return true
		}
		res, err := d.cr.watches.Unsubscribe(req.SessionID, req.URL)
		d.sendSessionReply(client, protocol.MsgChangeRequestUnsubResp, sm.RequestID, res, err)
		return true

	case protocol.MsgChangeRequestWatchListReq:
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		var list []protocol.ChangeRequestWatch
		if d.cr != nil {
			list = d.cr.watches.List(req.SessionID)
		}
		if list == nil {
			list = []protocol.ChangeRequestWatch{}
		}
		d.sendSessionReply(client, protocol.MsgChangeRequestWatchListResp, sm.RequestID, list, nil)
		return true

	case protocol.MsgWorktreeArchiveReq:
		var req protocol.WorktreeArchiveRequest
		_ = json.Unmarshal(sm.Data, &req)
		res, err := d.archiveWorktree(ctx, req)
		d.sendSessionReply(client, protocol.MsgWorktreeArchiveResp, sm.RequestID, res, err)
		return true
	}
	return false
}
