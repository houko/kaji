//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// workspaceCleanupInterval spaces the scheduled runs; workspaceCleanupStartupDelay keeps the first one off the daemon's busy start.
	workspaceCleanupInterval     = 24 * time.Hour
	workspaceCleanupStartupDelay = 10 * time.Minute
	// cleanupEvidenceConcurrency bounds parallel git reads and local file checks while previewing.
	cleanupEvidenceConcurrency = 4
	// spaceScanConcurrency bounds parallel worktree walks (Orca scans two repositories at a time).
	spaceScanConcurrency = 2
)

// cleanupSizeBudget bounds the measurement of a worktree a run is about to remove, for the freed bytes of its receipt.
var cleanupSizeBudget = worktree.SpaceBudget{Deadline: 5 * time.Second, MaxEntries: 200_000}

// workspaceCleanup holds the daily run timer, the in-flight run flag and the latest disk usage measured per workspace.
type workspaceCleanup struct {
	mu      sync.Mutex
	timer   *time.Timer
	nextRun time.Time
	running bool
	closed  bool
	space   map[string]protocol.WorkspaceSpaceUsage
}

// handleWorkspaceCleanupRPC serves workspace.cleanup.* and workspace.space.scan.
func (d *Daemon) handleWorkspaceCleanupRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceCleanupPreviewReq:
		var req protocol.WorkspaceCleanupPreviewRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.previewWorkspaceCleanup(ctx, req.ProjectID)
		d.sendSessionReply(client, protocol.MsgWorkspaceCleanupPreviewResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceCleanupRunReq:
		var req protocol.WorkspaceCleanupRunRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.runWorkspaceCleanup(protocol.CleanupTriggerManual, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceCleanupRunResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceCleanupReportReq:
		resp, err := d.workspaceCleanupReport()
		d.sendSessionReply(client, protocol.MsgWorkspaceCleanupReportResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceCleanupDeleteBranchesReq:
		var req protocol.WorkspaceCleanupDeleteBranchesRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp := d.deleteKeptBranches(ctx, req)
		d.sendSessionReply(client, protocol.MsgWorkspaceCleanupDeleteBranchesResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgWorkspaceSpaceScanReq:
		var req protocol.WorkspaceSpaceScanRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.scanWorkspaceSpace(ctx, req, func(p protocol.WorkspaceSpaceProgress) {
			_ = d.sendSessionEvent(client, protocol.MsgWorkspaceSpaceProgressEvent, p)
		})
		d.sendSessionReply(client, protocol.MsgWorkspaceSpaceScanResp, sm.RequestID, resp, err)
		return true
	}
	return false
}

// cwdSharedSentinel marks a cleaned directory shared by 2+ active workspaces (cannot match any workspace ID).
const cwdSharedSentinel = "\x00shared"

// cleanupWSRuntime aggregates per-workspace agent and terminal activity in a single pass
// without copying AgentSnapshot or TerminalInfo slices per workspace.
type cleanupWSRuntime struct {
	lastActivity    time.Time
	agentRunning    bool
	terminalRunning bool
}

// cleanupContext is what one evaluation pass reads once for every workspace.
type cleanupContext struct {
	cfg      protocol.DaemonConfig
	projects map[string]protocol.Project
	// scheduleRuns maps a run workspace to its run status.
	scheduleRuns map[string]string
	// arenaWinners holds the arena groups whose winner was adopted.
	arenaWinners map[string]bool
	active       []protocol.Workspace
	// unreadableProjects and unreadableActive are the projects and active workspaces whose record cannot be read.
	unreadableProjects map[string]bool
	unreadableActive   []store.UnreadableRow
	// Pre-indexed maps built once in loadCleanupContext to avoid O(W^2) samePath scans and 4*W List calls.
	cwdOwner  map[string]string
	wsRuntime map[string]cleanupWSRuntime
}

func (d *Daemon) loadCleanupContext() (cleanupContext, error) {
	cc := cleanupContext{
		cfg:                d.cfgMgr.Config(),
		projects:           map[string]protocol.Project{},
		scheduleRuns:       map[string]string{},
		arenaWinners:       map[string]bool{},
		unreadableProjects: map[string]bool{},
	}
	projects, unreadable, err := d.store.ScanProjects()
	if err != nil {
		return cc, err
	}
	for _, p := range projects {
		cc.projects[p.ID] = p
	}
	for _, p := range unreadable {
		cc.unreadableProjects[p.ID] = true
	}
	if schedules, err := d.store.ListSchedules(); err == nil {
		for _, sc := range schedules {
			runs, err := d.store.ListScheduleRuns(sc.ID, 200)
			if err != nil {
				continue
			}
			for _, r := range runs {
				if r.WorkspaceID != "" {
					cc.scheduleRuns[r.WorkspaceID] = r.Status
				}
			}
		}
	}
	if cc.active, cc.unreadableActive, err = d.store.ScanWorkspaces(false); err != nil {
		return cc, err
	}
	cc.cwdOwner = make(map[string]string, len(cc.active)+len(cc.unreadableActive))
	recordCwd := func(cwd, id string) {
		if cwd == "" {
			return
		}
		clean := filepath.Clean(cwd)
		if prev, exists := cc.cwdOwner[clean]; !exists {
			cc.cwdOwner[clean] = id
		} else if prev != id {
			cc.cwdOwner[clean] = cwdSharedSentinel
		}
	}
	for _, ws := range cc.active {
		if ws.ArenaGroupID != "" && ws.BoardStatus == protocol.BoardDone {
			cc.arenaWinners[ws.ArenaGroupID] = true
		}
		recordCwd(ws.Cwd, ws.ID)
	}
	for _, u := range cc.unreadableActive {
		recordCwd(u.Cwd, u.ID)
	}
	allSessions := d.sessions.List("", true)
	allTerms := d.terminals.List("")
	cc.wsRuntime = make(map[string]cleanupWSRuntime, len(cc.active))
	for i := range allSessions {
		a := &allSessions[i]
		if a.WorkspaceID == "" {
			continue
		}
		rt := cc.wsRuntime[a.WorkspaceID]
		if a.UpdatedAt.After(rt.lastActivity) {
			rt.lastActivity = a.UpdatedAt
		}
		if !a.Archived && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || protocol.SessionNeedsInput(*a)) {
			rt.agentRunning = true
		}
		cc.wsRuntime[a.WorkspaceID] = rt
	}
	for i := range allTerms {
		t := &allTerms[i]
		if t.WorkspaceID == "" {
			continue
		}
		rt := cc.wsRuntime[t.WorkspaceID]
		if t.CreatedAt.After(rt.lastActivity) {
			rt.lastActivity = t.CreatedAt
		}
		if t.ExitCode == nil && (t.Busy || t.CommandRunning) {
			rt.terminalRunning = true
		}
		cc.wsRuntime[t.WorkspaceID] = rt
	}
	return cc, nil
}

// rules resolves the cleanup rules of a workspace's project. A project whose record cannot be read may have turned cleanup off, so its workspaces are left alone.
func (cc cleanupContext) rules(ws protocol.Workspace) (protocol.WorkspaceCleanupRules, protocol.WorkspaceCleanupPolicySource) {
	if cc.unreadableProjects[ws.ProjectID] {
		return protocol.WorkspaceCleanupRules{}, protocol.CleanupPolicyProjectOff
	}
	var proj *protocol.Project
	if p, ok := cc.projects[ws.ProjectID]; ok {
		proj = &p
	}
	return protocol.ResolveWorkspaceCleanupRules(cc.cfg, proj)
}

// anyRuleEnabled reports whether a daemon-wide or project rule can clean up anything, which is when the daily run is scheduled.
func (cc cleanupContext) anyRuleEnabled() bool {
	if cc.cfg.WorkspaceCleanupRules().AnyEnabled() {
		return true
	}
	for _, p := range cc.projects {
		if p.Cleanup != nil && p.Cleanup.Mode == protocol.ProjectCleanupCustom && p.Cleanup.Rules != nil && p.Cleanup.Rules.AnyEnabled() {
			return true
		}
	}
	return false
}

// mergedCleanupRuleOn reports whether the merged rule is on daemon-wide or for some project, which keeps the auto-archive-on-merge latch watching PRs.
func (d *Daemon) mergedCleanupRuleOn() bool {
	cfg := d.cfgMgr.Config()
	if cfg.AutoArchiveMerge {
		return true
	}
	projects, err := d.store.ListProjects()
	if err != nil {
		return false
	}
	for _, p := range projects {
		if rules, _ := protocol.ResolveWorkspaceCleanupRules(cfg, &p); rules.Merged {
			return true
		}
	}
	return false
}

// workspaceMergedRuleOn reports whether the merged rule applies to the workspace's project. It does not when the project's record cannot be read.
func (d *Daemon) workspaceMergedRuleOn(ws protocol.Workspace) bool {
	var proj *protocol.Project
	if p, ok, err := d.store.GetProject(ws.ProjectID); err != nil {
		return false
	} else if ok {
		proj = &p
	}
	rules, _ := protocol.ResolveWorkspaceCleanupRules(d.cfgMgr.Config(), proj)
	return rules.Merged
}

// cleanupEvidence gathers a workspace's cleanup input: fresh local git state, the PR state the PR poller stored, live sessions, terminals and setup, and the schedule run or arena group it belongs to.
func (d *Daemon) cleanupEvidence(ctx context.Context, cc cleanupContext, ws protocol.Workspace) cleanupInput {
	in := cleanupInput{
		ws:            ws,
		setupRunning:  d.setupRunning(ws.ID),
		scheduleRun:   cc.scheduleRuns[ws.ID],
		arenaFinished: ws.ArenaGroupID != "" && ws.BoardStatus != protocol.BoardDone && (ws.Archived || cc.arenaWinners[ws.ArenaGroupID]),
	}
	if p, ok := cc.projects[ws.ProjectID]; ok && samePath(p.Path, ws.Cwd) {
		in.mainCheckout = true
	}
	// Nothing says whether a session whose record cannot be read has work here, so it counts as working.
	in.sessionRunning = d.sessions.HasUnreadable(ws.ID)

	last := ws.CreatedAt
	if ws.ArchivedAt != nil && ws.ArchivedAt.After(last) {
		last = *ws.ArchivedAt
	}
	if cc.wsRuntime != nil {
		if rt, ok := cc.wsRuntime[ws.ID]; ok {
			if rt.lastActivity.After(last) {
				last = rt.lastActivity
			}
			if rt.agentRunning {
				in.sessionRunning = true
			}
			if rt.terminalRunning {
				in.terminalRunning = true
			}
		}
	} else {
		for _, a := range d.sessions.List(ws.ID, true) {
			if a.UpdatedAt.After(last) {
				last = a.UpdatedAt
			}
			if !a.Archived && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || protocol.SessionNeedsInput(a)) {
				in.sessionRunning = true
			}
		}
		for _, t := range d.terminals.List(ws.ID) {
			if t.CreatedAt.After(last) {
				last = t.CreatedAt
			}
			if t.ExitCode == nil && (t.Busy || t.CommandRunning) {
				in.terminalRunning = true
			}
		}
	}
	in.lastActivity = last

	if cc.cwdOwner != nil {
		if ws.Cwd != "" {
			if owner := cc.cwdOwner[filepath.Clean(ws.Cwd)]; owner != "" && owner != ws.ID {
				in.shared = true
			}
		}
	} else {
		for _, other := range cc.active {
			if other.ID != ws.ID && samePath(other.Cwd, ws.Cwd) {
				in.shared = true
				break
			}
		}
		if !in.shared {
			for _, other := range cc.unreadableActive {
				if other.ID != ws.ID && samePath(other.Cwd, ws.Cwd) {
					in.shared = true
					break
				}
			}
		}
	}
	if pr := cleanupStoredPR(ws); pr != nil {
		in.git.PRState = strings.ToLower(pr.State)
		in.git.PRNumber = pr.Number
		in.git.PRURL = pr.URL
	}
	if ws.Kind != protocol.WorkspaceKindWorktree || !isDir(ws.Cwd) {
		return in
	}
	st := d.cleanupGitState(ctx, ws.Cwd, ws.BaseBranch, cleanupStoredPR(ws))
	in.git.Checked = st.Known
	in.git.Dirty = st.Status.Dirty
	in.git.Additions, in.git.Deletions = st.Status.Additions, st.Status.Deletions
	in.git.Unpushed = st.Unpushed
	in.git.UpstreamGone = st.UpstreamGone
	if pr := cleanupStoredPR(ws); in.git.PRState == "merged" && pr.HeadSHA != "" && st.Known {
		in.unlanded = !d.inPullRequest(ctx, ws.Cwd, st.Status.HeadSHA, pr) && !d.git.LandedIn(ctx, ws.Cwd, st.Status.HeadSHA, cmp.Or(pr.BaseBranch, ws.BaseBranch))
	}
	if rules, _ := cc.rules(ws); rules.FinishedSwarmWorkers && st.Known {
		in.swarmTaken = d.swarmWorkTaken(ctx, ws, st.Status)
	}
	return in
}

// cleanupGitState reads the local git state of cwd without counting commits as unpushed whose work is known to have landed in base. pr is the change request last seen for the checkout.
func (d *Daemon) cleanupGitState(ctx context.Context, cwd, base string, pr *protocol.PullRequestInfo) git.WorktreeCleanupState {
	st := d.git.WorktreeCleanupState(ctx, cwd, base)
	// A squash or rebase merge leaves the branch's own commits off every remote once the PR branch is deleted; the merged PR's head being HEAD proves they are in the PR.
	if pr != nil && strings.EqualFold(pr.State, "merged") && pr.HeadSHA != "" && pr.HeadSHA == st.Status.HeadSHA {
		st.Unpushed = 0
	}
	// Without a recorded pull request, as after a squash or rebase merge made with git or on another computer, git can still prove that the base branch has the work.
	if st.Unpushed > 0 && d.git.LandedIn(ctx, cwd, st.Status.HeadSHA, base) {
		st.Unpushed = 0
	}
	return st
}

// inPullRequest reports whether the pull request pr has commit, going by its head as the forge has it.
func (d *Daemon) inPullRequest(ctx context.Context, cwd, commit string, pr *protocol.PullRequestInfo) bool {
	return pr != nil && commit != "" && pr.HeadSHA != "" && (commit == pr.HeadSHA || d.git.IsAncestor(ctx, cwd, commit, pr.HeadSHA))
}

func cleanupStoredPR(ws protocol.Workspace) *protocol.PullRequestInfo {
	if ws.CheckoutStatus == nil {
		return nil
	}
	return ws.CheckoutStatus.PullRequest
}

// workspaceLastActivity is the latest of the workspace's creation, archive, session updates and terminal launches.
func (d *Daemon) workspaceLastActivity(ws protocol.Workspace) time.Time {
	last := ws.CreatedAt
	if ws.ArchivedAt != nil && ws.ArchivedAt.After(last) {
		last = *ws.ArchivedAt
	}
	for _, a := range d.sessions.List(ws.ID, true) {
		if a.UpdatedAt.After(last) {
			last = a.UpdatedAt
		}
	}
	for _, t := range d.terminals.List(ws.ID) {
		if t.CreatedAt.After(last) {
			last = t.CreatedAt
		}
	}
	return last
}

// evaluateWorkspace gathers the evidence of one workspace and decides; a deletion first looks for other repositories inside the worktree and, under keep_when any_local_files, checks the gitignored files only the worktree holds.
func (d *Daemon) evaluateWorkspace(ctx context.Context, cc cleanupContext, ws protocol.Workspace, mode cleanupMode, now time.Time) (cleanupInput, cleanupVerdict, protocol.WorkspaceCleanupRules) {
	rules, source := cc.rules(ws)
	in := d.cleanupEvidence(ctx, cc, ws)
	v := evaluateCleanup(in, rules, source, now, mode)
	if v.action == protocol.CleanupDelete && !mode.force {
		nested := d.git.NestedRepositories(ctx, ws.Cwd)
		in.nested = &nested
		v = evaluateCleanup(in, rules, source, now, mode)
	}
	if v.action == protocol.CleanupDelete && !mode.force && rules.EffectiveKeepWhen() == protocol.KeepWhenAnyLocalFiles {
		files := d.workspaceLocalFilesAtRisk(ctx, ws)
		in.localFiles = &files
		v = evaluateCleanup(in, rules, source, now, mode)
	}
	return in, v, rules
}

// cleanupTargets lists the workspaces cleanup looks at: worktree workspaces, archived ones only while their directory is still on disk.
func (d *Daemon) cleanupTargets(projectID string) ([]protocol.Workspace, error) {
	all, err := d.store.ListWorkspaces(true)
	if err != nil {
		return nil, err
	}
	var out []protocol.Workspace
	for _, ws := range all {
		if ws.Kind != protocol.WorkspaceKindWorktree || (projectID != "" && ws.ProjectID != projectID) {
			continue
		}
		if ws.Archived && !isDir(ws.Cwd) {
			continue
		}
		out = append(out, ws)
	}
	return out, nil
}

// previewWorkspaceCleanup serves workspace.cleanup.preview: every candidate with its evidence and what a run would do now.
func (d *Daemon) previewWorkspaceCleanup(ctx context.Context, projectID string) (protocol.WorkspaceCleanupPreview, error) {
	now := time.Now().UTC()
	out := protocol.WorkspaceCleanupPreview{EvaluatedAt: now}
	cc, err := d.loadCleanupContext()
	if err != nil {
		return out, err
	}
	targets, err := d.cleanupTargets(projectID)
	if err != nil {
		return out, err
	}
	out.Candidates = make([]protocol.WorkspaceCleanupCandidate, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, cleanupEvidenceConcurrency)
	for i, ws := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			in, v, _ := d.evaluateWorkspace(ctx, cc, ws, cleanupMode{}, now)
			out.Candidates[i] = d.cleanupCandidate(cc, in, v)
		}()
	}
	wg.Wait()
	slices.SortStableFunc(out.Candidates, func(a, b protocol.WorkspaceCleanupCandidate) int {
		if ra, rb := cleanupActionRank(a.Action), cleanupActionRank(b.Action); ra != rb {
			return ra - rb
		}
		return a.LastActivityAt.Compare(b.LastActivityAt)
	})
	return out, nil
}

func cleanupActionRank(a protocol.WorkspaceCleanupAction) int {
	switch a {
	case protocol.CleanupDelete:
		return 0
	case protocol.CleanupArchive:
		return 1
	}
	return 2
}

func (d *Daemon) cleanupCandidate(cc cleanupContext, in cleanupInput, v cleanupVerdict) protocol.WorkspaceCleanupCandidate {
	ws := in.ws
	c := protocol.WorkspaceCleanupCandidate{
		WorkspaceID:        ws.ID,
		ProjectID:          ws.ProjectID,
		ProjectName:        cc.projects[ws.ProjectID].Name,
		Title:              ws.Title,
		Branch:             ws.Branch,
		Path:               ws.Cwd,
		Archived:           ws.Archived,
		LastActivityAt:     in.lastActivity,
		Git:                in.git,
		LocalFiles:         in.localFiles,
		NestedRepositories: in.nested,
		Action:             v.action,
		Reason:             v.reason,
		Keep:               v.keep,
		DaysLeft:           v.daysLeft,
	}
	if usage, ok := d.cachedSpace(ws.ID); ok {
		c.SizeKnown = true
		c.SizeBytes = usage.TotalBytes
		c.ReclaimableBytes = usage.ReclaimableBytes
	}
	return c
}

// errCleanupRunning refuses a second concurrent run.
var errCleanupRunning = errors.New("a workspace cleanup run is already in progress")

// runWorkspaceCleanup runs the rules over every workspace, or cleans up the listed ones, and records the receipt. Each workspace is re-evaluated from fresh evidence right before it is touched, and rule runs never force.
func (d *Daemon) runWorkspaceCleanup(trigger string, req protocol.WorkspaceCleanupRunRequest) (protocol.WorkspaceCleanupRun, error) {
	manual := len(req.WorkspaceIDs) > 0
	return d.cleanUpWorkspaces(context.Background(), trigger, req.WorkspaceIDs, cleanupMode{manual: manual, force: manual && req.Force})
}

// cleanUpWorkspaces is runWorkspaceCleanup in a mode of its own. When ctx ends it stops before the next workspace.
func (d *Daemon) cleanUpWorkspaces(ctx context.Context, trigger string, ids []string, mode cleanupMode) (protocol.WorkspaceCleanupRun, error) {
	c := &d.cleanup
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return protocol.WorkspaceCleanupRun{}, errCleanupRunning
	}
	c.running = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()
	}()

	run := protocol.WorkspaceCleanupRun{ID: "cleanup-" + uuid.NewString()[:8], Trigger: trigger, StartedAt: time.Now().UTC()}
	cc, err := d.loadCleanupContext()
	if err != nil {
		return run, err
	}
	manual := mode.manual
	var targets []protocol.Workspace
	if len(ids) > 0 {
		for _, id := range ids {
			ws, ok, err := d.store.GetWorkspace(id)
			if err != nil || !ok {
				run.Rows = append(run.Rows, protocol.WorkspaceCleanupRunRow{WorkspaceID: id, Title: id, Outcome: protocol.CleanupKept, Keep: protocol.KeepWorkspaceMissing})
				continue
			}
			targets = append(targets, ws)
		}
	} else {
		list := func() ([]protocol.Workspace, error) { return d.cleanupTargets("") }
		if mode.gc {
			list = d.gcTargets
		}
		if targets, err = list(); err != nil {
			return run, err
		}
	}
	merged := d.newMergedReader()
	for _, ws := range targets {
		if ctx.Err() != nil {
			break
		}
		if !manual && ws.Archived && !isDir(ws.Cwd) {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if mode.gc {
			ws = merged.read(ctx, ws, true)
		}
		_, v, rules := d.evaluateWorkspace(ctx, cc, ws, mode, time.Now().UTC())
		row := protocol.WorkspaceCleanupRunRow{WorkspaceID: ws.ID, ProjectID: ws.ProjectID, Title: ws.Title, Branch: ws.Branch, Path: ws.Cwd, Reason: v.reason}
		if pr := cleanupStoredPR(ws); pr != nil && v.reason == protocol.CleanupReasonMerged {
			// It is recorded with the archive, so that the workspace stays when the user brings it back.
			row.PullRequest, ws.AutoArchivedPRURL = pr.URL, pr.URL
		}
		switch v.action {
		case protocol.CleanupKeep:
			row.Outcome, row.Keep, row.DaysLeft = protocol.CleanupKept, v.keep, v.daysLeft
			if !manual && cleanupUnwatched(v.keep) {
				cancel()
				continue
			}
		case protocol.CleanupArchive:
			d.archiveForCleanup(ws, &row)
		case protocol.CleanupDelete:
			d.deleteForCleanup(ctx, ws, rules, mode.force, &row)
		}
		cancel()
		run.Rows = append(run.Rows, row)
		// Later workspaces see this one as gone when they check for a shared directory or a winning lane.
		if row.Outcome != protocol.CleanupKept {
			if refreshed, err := d.loadCleanupContext(); err == nil {
				cc = refreshed
			}
		}
	}
	finishCleanupRun(&run)
	d.noteMergedWorktrees(run, ids, ctx.Err() == nil)
	if (trigger == protocol.CleanupTriggerGC || trigger == protocol.CleanupTriggerMerged) && run.Removed == 0 && run.Failed == 0 {
		// It runs often, and a receipt that says nothing would push out one that does.
		return run, nil
	}
	if err := d.store.SaveWorkspaceCleanupRun(run); err != nil {
		d.logger().Warn("save workspace cleanup run", "err", err)
	}
	d.logger().Info("workspace cleanup run", "trigger", trigger, "removed", run.Removed, "archived", run.Archived, "kept", run.Kept, "failed", run.Failed)
	return run, nil
}

// cleanupUnwatched lists the keep causes no rule watches; a rule run's receipt leaves them out.
func cleanupUnwatched(k protocol.WorkspaceCleanupKeepCause) bool {
	switch k {
	case protocol.KeepNotRemovable, protocol.KeepProjectOff, protocol.KeepRulesOff, protocol.KeepNoRule:
		return true
	}
	return false
}

// finishCleanupRun counts the outcomes and orders acted-on rows before kept ones.
func finishCleanupRun(run *protocol.WorkspaceCleanupRun) {
	run.FinishedAt = time.Now().UTC()
	for _, row := range run.Rows {
		switch row.Outcome {
		case protocol.CleanupRemoved:
			run.Removed++
			run.FreedBytes += row.SizeBytes
		case protocol.CleanupArchived:
			run.Archived++
		case protocol.CleanupKept:
			run.Kept++
		case protocol.CleanupFailed:
			run.Failed++
		}
	}
	slices.SortStableFunc(run.Rows, func(a, b protocol.WorkspaceCleanupRunRow) int {
		ka, kb := a.Outcome == protocol.CleanupKept, b.Outcome == protocol.CleanupKept
		switch {
		case ka == kb:
			return 0
		case kb:
			return -1
		}
		return 1
	})
}

func (d *Daemon) archiveForCleanup(ws protocol.Workspace, row *protocol.WorkspaceCleanupRunRow) {
	if _, err := d.archiveWorkspace(ws, false, false); err != nil {
		row.Outcome, row.Error = protocol.CleanupFailed, err.Error()
		return
	}
	row.Outcome = protocol.CleanupArchived
}

// deleteForCleanup archives the workspace, removes its worktree and then deletes its branch when its work is in the base branch; any other branch is kept and reported for review.
func (d *Daemon) deleteForCleanup(ctx context.Context, ws protocol.Workspace, rules protocol.WorkspaceCleanupRules, force bool, row *protocol.WorkspaceCleanupRunRow) {
	onDisk := isDir(ws.Cwd)
	if onDisk {
		usage, ok := d.cachedSpace(ws.ID)
		if !ok || usage.Partial {
			usage = worktree.MeasureSpace(ctx, ws.Cwd, cleanupSizeBudget)
		}
		row.SizeBytes = usage.TotalBytes
	}
	var err error
	if force || rules.EffectiveKeepWhen() != protocol.KeepWhenAnyLocalFiles {
		_, err = d.archiveWorkspaceContents(ws, onDisk, force)
	} else {
		_, err = d.archiveWorkspace(ws, onDisk, false)
	}
	var atRisk *protocol.AtRiskLocalFilesError
	switch {
	case errors.As(err, &atRisk):
		row.Outcome, row.Keep = protocol.CleanupKept, protocol.KeepLocalFiles
		return
	case errors.Is(err, errUncommittedWorktree):
		row.Outcome, row.Keep = protocol.CleanupKept, protocol.KeepUncommitted
		return
	case err != nil:
		row.Outcome, row.Error = protocol.CleanupFailed, err.Error()
		return
	}
	if onDisk {
		err := d.waitWorktreeRemoval(ws.ID)
		if isDir(ws.Cwd) {
			row.Outcome = protocol.CleanupFailed
			row.Error = fmt.Sprintf("the workspace was archived but its worktree is still at %s", ws.Cwd)
			if err != nil {
				row.Error += ": " + err.Error()
			}
			return
		}
	}
	row.Outcome = protocol.CleanupRemoved
	d.forgetSpace(ws.ID)
	if branch := d.cleanupDeletableBranch(ws); branch != "" {
		dir, pr := d.worktreeSourceCheckout(ws), cleanupStoredPR(ws)
		del := func() error { return d.git.DeleteLandedBranch(ctx, dir, branch, ws.BaseBranch) }
		if row.Reason == protocol.CleanupReasonMerged && d.inPullRequest(ctx, dir, d.git.BranchCommit(ctx, dir, branch), pr) {
			// The forge merged these commits, whatever git knows of it here.
			del = func() error { return d.git.ForceDeleteBranch(ctx, dir, branch) }
		}
		if err := del(); err != nil {
			row.BranchKept, row.BranchError, row.BranchCommit = branch, err.Error(), d.git.BranchCommit(ctx, dir, branch)
		}
	}
}

// cleanupDeletableBranch is the workspace's own branch when cleanup may try to delete it: not the base branch and not used by another workspace.
func (d *Daemon) cleanupDeletableBranch(ws protocol.Workspace) string {
	branch := strings.TrimSpace(ws.Branch)
	if branch == "" || branch == ws.BaseBranch || (ws.CheckoutStatus != nil && branch == ws.CheckoutStatus.BaseBranch) {
		return ""
	}
	all, unreadable, err := d.store.ScanWorkspaces(true)
	if err != nil {
		return ""
	}
	for _, other := range unreadable {
		// It may be on this branch.
		if other.ID != ws.ID && other.ParentID == ws.ProjectID {
			return ""
		}
	}
	for _, other := range all {
		if other.ID != ws.ID && other.Branch == branch && other.ProjectID == ws.ProjectID && (!other.Archived || isDir(other.Cwd)) {
			return ""
		}
	}
	return branch
}

// waitWorktreeRemoval waits for the background teardown and removal archiveWorkspace started and returns why the worktree is still on disk, errWorkspaceRestored when an undo ended it, nil when the worktree is gone or was meant to stay.
func (d *Daemon) waitWorktreeRemoval(workspaceID string) error {
	d.lifecycle.mu.Lock()
	d.lifecycle.ensure()
	op := d.lifecycle.archives[workspaceID]
	d.lifecycle.mu.Unlock()
	if op != nil {
		<-op.done
		if op.undone {
			return errWorkspaceRestored
		}
	}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if ok && !ws.Archived {
		return errWorkspaceRestored
	}
	if ok && ws.WorktreeRemovalError != nil {
		return errors.New(ws.WorktreeRemovalError.Message)
	}
	return nil
}

// deleteKeptBranches serves workspace.cleanup.delete_branches: force-delete branches of archived workspaces whose worktree is gone, as the user chose after reviewing them. A branch that has moved since the cleanup kept it stays.
func (d *Daemon) deleteKeptBranches(ctx context.Context, req protocol.WorkspaceCleanupDeleteBranchesRequest) protocol.WorkspaceCleanupDeleteBranchesResponse {
	var resp protocol.WorkspaceCleanupDeleteBranchesResponse
	for _, ref := range req.Branches {
		res := protocol.WorkspaceCleanupBranchResult{WorkspaceCleanupBranchRef: ref}
		ws, ok, err := d.store.GetWorkspace(ref.WorkspaceID)
		switch {
		case err != nil:
			res.Error = err.Error()
		case !ok:
			res.Error = "workspace not found"
		case ws.Branch != ref.Branch || ref.Branch == "":
			res.Error = fmt.Sprintf("branch %q does not belong to this workspace", ref.Branch)
		case !ws.Archived || isDir(ws.Cwd):
			res.Error = "the workspace still has its worktree; clean it up first"
		default:
			dir := d.worktreeSourceCheckout(ws)
			commit := d.git.BranchCommit(ctx, dir, ref.Branch)
			if kept := d.keptBranchCommit(ref); kept != "" && commit != "" && commit != kept {
				res.Error = fmt.Sprintf("the branch has moved from %.12s to %.12s since the cleanup kept it; delete it with git if that work can go too", kept, commit)
			} else if err := d.git.ForceDeleteBranch(ctx, dir, ref.Branch); err != nil {
				res.Error = err.Error()
			} else {
				res.Deleted, res.Commit = true, commit
			}
		}
		resp.Results = append(resp.Results, res)
	}
	return resp
}

// keptBranchCommit is where a branch pointed when the last cleanup kept it, or "" when no recorded run says.
func (d *Daemon) keptBranchCommit(ref protocol.WorkspaceCleanupBranchRef) string {
	runs, err := d.store.ListWorkspaceCleanupRuns()
	if err != nil {
		return ""
	}
	for _, run := range runs {
		for _, row := range run.KeptBranches() {
			if row.WorkspaceID == ref.WorkspaceID && row.BranchKept == ref.Branch {
				return row.BranchCommit
			}
		}
	}
	return ""
}

// workspaceCleanupReport serves workspace.cleanup.report.
func (d *Daemon) workspaceCleanupReport() (protocol.WorkspaceCleanupReport, error) {
	runs, err := d.store.ListWorkspaceCleanupRuns()
	if err != nil {
		return protocol.WorkspaceCleanupReport{}, err
	}
	report := protocol.WorkspaceCleanupReport{Runs: runs}
	if report.Runs == nil {
		report.Runs = []protocol.WorkspaceCleanupRun{}
	}
	c := &d.cleanup
	c.mu.Lock()
	report.Running = c.running
	next := c.nextRun
	c.mu.Unlock()
	if cc, err := d.loadCleanupContext(); err == nil && cc.anyRuleEnabled() && !next.IsZero() {
		report.NextRunAt = &next
	}
	return report, nil
}

// scheduleWorkspaceCleanup arms the daily run: a day after the last scheduled run, but never sooner than the startup delay.
func (d *Daemon) scheduleWorkspaceCleanup() {
	delay := workspaceCleanupStartupDelay
	if runs, err := d.store.ListWorkspaceCleanupRuns(); err == nil {
		for _, r := range runs {
			if r.Trigger == protocol.CleanupTriggerScheduled {
				if wait := time.Until(r.StartedAt.Add(workspaceCleanupInterval)); wait > delay {
					delay = wait
				}
				break
			}
		}
	}
	d.armWorkspaceCleanup(delay)
}

func (d *Daemon) armWorkspaceCleanup(delay time.Duration) {
	c := &d.cleanup
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if c.timer != nil {
		c.timer.Stop()
	}
	c.nextRun = time.Now().UTC().Add(delay)
	c.timer = time.AfterFunc(delay, func() {
		if cc, err := d.loadCleanupContext(); err == nil && cc.anyRuleEnabled() {
			if _, err := d.runWorkspaceCleanup(protocol.CleanupTriggerScheduled, protocol.WorkspaceCleanupRunRequest{}); err != nil && !errors.Is(err, errCleanupRunning) {
				d.logger().Warn("scheduled workspace cleanup failed", "err", err)
			}
		}
		d.armWorkspaceCleanup(workspaceCleanupInterval)
	})
}

// stopWorkspaceCleanup cancels the daily run on shutdown.
func (d *Daemon) stopWorkspaceCleanup() {
	c := &d.cleanup
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (d *Daemon) cachedSpace(workspaceID string) (protocol.WorkspaceSpaceUsage, bool) {
	c := &d.cleanup
	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.space[workspaceID]
	return u, ok
}

func (d *Daemon) rememberSpace(u protocol.WorkspaceSpaceUsage) {
	c := &d.cleanup
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.space == nil {
		c.space = map[string]protocol.WorkspaceSpaceUsage{}
	}
	c.space[u.WorkspaceID] = u
}

func (d *Daemon) forgetSpace(workspaceID string) {
	c := &d.cleanup
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.space, workspaceID)
}

// scanWorkspaceSpace serves workspace.space.scan: it measures each worktree with a budgeted walk, two at a time, reports every finished worktree through progress, and remembers the sizes for cleanup previews.
func (d *Daemon) scanWorkspaceSpace(ctx context.Context, req protocol.WorkspaceSpaceScanRequest, progress func(protocol.WorkspaceSpaceProgress)) (protocol.WorkspaceSpaceScanResult, error) {
	out := protocol.WorkspaceSpaceScanResult{ScanID: req.ScanID}
	targets, err := d.cleanupTargets(req.ProjectID)
	if err != nil {
		return out, err
	}
	if len(req.WorkspaceIDs) > 0 {
		targets = slices.DeleteFunc(targets, func(ws protocol.Workspace) bool { return !slices.Contains(req.WorkspaceIDs, ws.ID) })
	}
	targets = slices.DeleteFunc(targets, func(ws protocol.Workspace) bool { return !isDir(ws.Cwd) })
	out.Workspaces = make([]protocol.WorkspaceSpaceUsage, len(targets))
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		done int
	)
	sem := make(chan struct{}, spaceScanConcurrency)
	for i, ws := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			usage := worktree.MeasureSpace(ctx, ws.Cwd, worktree.DefaultSpaceBudget)
			usage.WorkspaceID, usage.ProjectID, usage.Title, usage.Archived = ws.ID, ws.ProjectID, ws.Title, ws.Archived
			out.Workspaces[i] = usage
			if usage.Error == "" && ctx.Err() == nil {
				d.rememberSpace(usage)
			}
			// Reporting under the lock keeps Done increasing in the order the events go out.
			mu.Lock()
			defer mu.Unlock()
			done++
			if progress != nil {
				progress(protocol.WorkspaceSpaceProgress{ScanID: req.ScanID, Done: done, Total: len(targets), Usage: usage})
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	slices.SortStableFunc(out.Workspaces, func(a, b protocol.WorkspaceSpaceUsage) int {
		switch {
		case a.TotalBytes > b.TotalBytes:
			return -1
		case a.TotalBytes < b.TotalBytes:
			return 1
		}
		return strings.Compare(a.Title, b.Title)
	})
	for _, u := range out.Workspaces {
		out.TotalBytes += u.TotalBytes
		out.ReclaimableBytes += u.ReclaimableBytes
	}
	return out, nil
}
