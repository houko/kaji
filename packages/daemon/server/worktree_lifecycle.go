//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// setupProgressInterval throttles output-driven setup progress broadcasts; command start/finish events are always sent.
const setupProgressInterval = 150 * time.Millisecond

// autoTerminalReadyTimeout bounds the wait for a new terminal's first output before typing its command (Paseo WORKTREE_BOOTSTRAP_TERMINAL_READY_TIMEOUT_MS).
const autoTerminalReadyTimeout = 1500 * time.Millisecond

// worktreeLifecycle tracks background setup runs, their latest snapshots, and in-flight archive teardowns per workspace.
type worktreeLifecycle struct {
	mu        sync.Mutex
	setups    map[string]*lifecycleOp
	snapshots map[string]protocol.WorkspaceSetupSnapshot
	archives  map[string]*lifecycleOp
	stopping  bool
}

// errUncommittedWorktree refuses an archive that would have to delete uncommitted work.
var errUncommittedWorktree = errors.New("uncommitted changes")

// errWorkspaceRestored ends an archive whose workspace came back during the teardown.
var errWorkspaceRestored = errors.New("was restored while its worktree was being removed, so it is not archived")

type lifecycleOp struct {
	cancel context.CancelFunc
	// abort cuts short what cancel lets finish: the deletion of a worktree, which it leaves half done. nil for a setup run.
	abort context.CancelFunc
	done  chan struct{}
	// undone tells, once done is closed, that an undo ended the removal of a worktree.
	undone bool
}

const (
	// worktreeRemovalTimeout is how long deleting a worktree may take. One with build output holds hundreds of thousands of files.
	worktreeRemovalTimeout = 10 * time.Minute
	// removalStopGrace is how long a daemon that stops waits for a worktree being deleted. The app kills a daemon that has not stopped after eight seconds, and nothing would say then that the worktree is half deleted.
	removalStopGrace = 4 * time.Second
)

func (l *worktreeLifecycle) ensure() {
	if l.setups == nil {
		l.setups = make(map[string]*lifecycleOp)
		l.snapshots = make(map[string]protocol.WorkspaceSetupSnapshot)
		l.archives = make(map[string]*lifecycleOp)
	}
}

// stopAll cancels every setup run and archive teardown and waits for them, used on daemon shutdown.
func (l *worktreeLifecycle) stopAll() {
	l.mu.Lock()
	l.ensure()
	l.stopping = true
	var ops []*lifecycleOp
	for _, op := range l.setups {
		ops = append(ops, op)
	}
	for _, op := range l.archives {
		ops = append(ops, op)
	}
	l.mu.Unlock()
	for _, op := range ops {
		op.cancel()
		if op.abort != nil {
			defer time.AfterFunc(removalStopGrace, op.abort).Stop()
		}
	}
	for _, op := range ops {
		<-op.done
	}
}

// handleWorktreeLifecycleRPC serves workspace.setup.*, workspace.recovery.* and workspace.archive.inspect requests.
func (d *Daemon) handleWorktreeLifecycleRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceSetupRunReq:
		var req protocol.WorkspaceSetupRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.runWorkspaceSetupRequest(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceSetupRunResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceSetupStatusReq:
		var req protocol.WorkspaceSetupRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.workspaceSetupStatus(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceSetupStatusResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceRecoveryInspectReq:
		var req protocol.WorkspaceRecoveryRequest
		_ = json.Unmarshal(sm.Data, &req)
		state, _ := d.inspectWorkspaceRecovery(req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceRecoveryInspectResp, sm.RequestID, state, nil)
		return true

	case protocol.MsgWorkspaceArchiveInspectReq:
		var req protocol.WorkspaceArchiveInspectRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.inspectWorkspaceArchive(ctx, req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceArchiveInspectResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgWorkspaceRecoveryRestoreReq:
		var req protocol.WorkspaceRecoveryRequest
		_ = json.Unmarshal(sm.Data, &req)
		resp, err := d.restoreWorkspaceRecovery(ctx, req.WorkspaceID)
		d.sendSessionReply(client, protocol.MsgWorkspaceRecoveryRestoreResp, sm.RequestID, resp, err)
		return true
	}
	return false
}

// worktreeRuntimeEnv is the PASEO_*/KAJI_* environment of a worktree workspace; other kinds have none.
func (d *Daemon) worktreeRuntimeEnv(ws protocol.Workspace) map[string]string {
	if ws.Kind != protocol.WorkspaceKindWorktree {
		return nil
	}
	return worktree.RuntimeEnv(d.worktreeSourceCheckout(ws), ws.Cwd, ws.Branch, ws.WorktreePort)
}

// sessionWorktreeEnv is the part of worktreeRuntimeEnv that sessions get in their turns. The .env is not in it, as an API key there would move a session's CLI from a subscription to paid use. Neither is the branch, which changes: a provider that keeps a process per session replaces it when the environment does, and ends its background work with it.
func (d *Daemon) sessionWorktreeEnv(workspaceID string) map[string]string {
	ws, ok, _ := d.store.GetWorkspace(workspaceID)
	if !ok {
		return nil
	}
	env := d.worktreeRuntimeEnv(ws)
	delete(env, "KAJI_BRANCH_NAME")
	delete(env, "PASEO_BRANCH_NAME")
	return env
}

// workspaceProcessEnv is the environment for processes the daemon starts in a workspace (terminals, scripts, lifecycle commands): the worktree runtime env, overridden by the user's .env and workspace variables, and the workspace's secrets over all of them. The runtime env and secret values stay out of the workspace env editor.
func (d *Daemon) workspaceProcessEnv(workspaceID, cwd string) map[string]string {
	var ws *protocol.Workspace
	var runtimeEnv map[string]string
	if workspaceID != "" {
		if found, ok, _ := d.store.GetWorkspace(workspaceID); ok {
			ws = &found
			runtimeEnv = d.worktreeRuntimeEnv(found)
		}
	}
	merged, _, _, _ := mergeWorkspaceEnvWith(ws, cwd)
	if len(runtimeEnv) == 0 {
		return d.withWorkspaceSecrets(workspaceID, merged)
	}
	env := make(map[string]string, len(runtimeEnv)+len(merged))
	for k, v := range runtimeEnv {
		env[k] = v
	}
	for k, v := range merged {
		env[k] = v
	}
	return d.withWorkspaceSecrets(workspaceID, env)
}

// worktreeSourceCheckout is the repository root a worktree workspace was created from.
func (d *Daemon) worktreeSourceCheckout(ws protocol.Workspace) string {
	if ws.OriginalWorkDir != "" {
		return ws.OriginalWorkDir
	}
	if p, ok, _ := d.store.GetProject(ws.ProjectID); ok {
		return p.Path
	}
	return ""
}

func projectAllowsSetup(proj *protocol.Project, hash string) bool {
	return hash == "" || (proj != nil && slices.Contains(proj.AllowedSetupHashes, hash))
}

// prepareWorktreeLifecycle assigns the worktree port and applies the trust gate before a new worktree workspace is first saved. Commands typed into Kaji's project settings are trusted; commands committed to the repository (paseo.json / kaji.yaml) must be allowed once per project and command set, the role Paseo's untrusted-source gate plays.
func (d *Daemon) prepareWorktreeLifecycle(ws *protocol.Workspace, proj *protocol.Project) {
	if port, err := worktree.FreePort(); err == nil {
		ws.WorktreePort = port
	}
	cfg, err := worktree.Load(ws.Cwd)
	if err != nil {
		return
	}
	ws.SetupBlocked = cfg.HasRepoCommands() && !projectAllowsSetup(proj, cfg.Hash())
}

// startCreatedWorktreeSetup publishes the blocked state or starts the background setup of a freshly created worktree workspace.
func (d *Daemon) startCreatedWorktreeSetup(ws protocol.Workspace) {
	if ws.UntrustedSource != nil {
		// A fork's PR checkout runs no setup until the user trusts it; trustWorkspace starts it then.
		return
	}
	if ws.SetupBlocked {
		d.publishSetupSnapshot(ws.ID, d.blockedSetupSnapshot(ws))
		return
	}
	d.startWorkspaceSetup(ws)
}

func (d *Daemon) blockedSetupSnapshot(ws protocol.Workspace) protocol.WorkspaceSetupSnapshot {
	snap := protocol.WorkspaceSetupSnapshot{
		Status: protocol.SetupBlocked,
		Detail: worktree.NewProgress(ws.Cwd, ws.Branch).Detail(),
	}
	if cfg, err := worktree.Load(ws.Cwd); err == nil {
		snap.PendingCommands = cfg.PendingCommands()
	}
	return snap
}

func (d *Daemon) publishSetupSnapshot(workspaceID string, snap protocol.WorkspaceSetupSnapshot) {
	snap = d.redactSetupSnapshot(workspaceID, snap)
	d.lifecycle.mu.Lock()
	d.lifecycle.ensure()
	d.lifecycle.snapshots[workspaceID] = snap
	d.lifecycle.mu.Unlock()
	d.broadcastSessionEvent(protocol.MsgWorkspaceSetupProgressEvent, protocol.WorkspaceSetupProgress{WorkspaceID: workspaceID, WorkspaceSetupSnapshot: snap})
}

// startWorkspaceSetup runs the workspace's setup commands in the background. It returns false when a run is already in progress.
func (d *Daemon) startWorkspaceSetup(ws protocol.Workspace) bool {
	l := &d.lifecycle
	l.mu.Lock()
	l.ensure()
	if _, running := l.setups[ws.ID]; running {
		l.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &lifecycleOp{cancel: cancel, done: make(chan struct{})}
	l.setups[ws.ID] = op
	l.mu.Unlock()

	progress := worktree.NewProgress(ws.Cwd, ws.Branch)
	d.publishSetupSnapshot(ws.ID, protocol.WorkspaceSetupSnapshot{Status: protocol.SetupRunning, Detail: progress.Detail()})
	go func() {
		defer func() {
			l.mu.Lock()
			if l.setups[ws.ID] == op {
				delete(l.setups, ws.ID)
			}
			l.mu.Unlock()
			cancel()
			close(op.done)
		}()
		d.runWorkspaceSetup(ctx, ws, progress)
	}()
	return true
}

// stopWorkspaceSetup aborts a running setup and waits for it to finish (Paseo WorkspaceSetupRuntime.stop).
func (d *Daemon) stopWorkspaceSetup(workspaceID string) {
	d.lifecycle.mu.Lock()
	d.lifecycle.ensure()
	op := d.lifecycle.setups[workspaceID]
	d.lifecycle.mu.Unlock()
	if op != nil {
		op.cancel()
		<-op.done
	}
}

// setupThrottle coalesces output-driven progress broadcasts and drops any that would land after the final status.
type setupThrottle struct {
	mu       sync.Mutex
	last     time.Time
	timer    *time.Timer
	finished bool
	publish  func()
}

// notify publishes now or schedules a coalesced publish. Publishing happens under t.mu so that finish waits for an in-flight publish and no running snapshot can overwrite the final status.
func (t *setupThrottle) notify(force bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	if force || time.Since(t.last) >= setupProgressInterval {
		if t.timer != nil {
			t.timer.Stop()
			t.timer = nil
		}
		t.last = time.Now()
		t.publish()
		return
	}
	if t.timer == nil {
		t.timer = time.AfterFunc(setupProgressInterval, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.timer = nil
			if t.finished {
				return
			}
			t.last = time.Now()
			t.publish()
		})
	}
}

func (t *setupThrottle) finish() {
	t.mu.Lock()
	t.finished = true
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	t.mu.Unlock()
}

// runWorkspaceSetup mirrors Paseo's runWorktreeSetupInBackground: run the setup commands with streamed progress, then open the configured worktree terminals.
func (d *Daemon) runWorkspaceSetup(ctx context.Context, ws protocol.Workspace, progress *worktree.Progress) {
	fail := func(err error) {
		d.publishSetupSnapshot(ws.ID, protocol.WorkspaceSetupSnapshot{Status: protocol.SetupFailed, Detail: progress.Detail(), Error: err.Error()})
	}
	cfg, err := worktree.Load(ws.Cwd)
	if err != nil {
		fail(err)
		return
	}
	commands := cfg.Setup
	if len(commands) == 0 {
		if proj, ok, _ := d.store.GetProject(ws.ProjectID); ok && strings.TrimSpace(proj.WorktreeSetup) != "" {
			commands = []string{proj.WorktreeSetup}
		}
	}
	if ws.Kind == protocol.WorkspaceKindWorktree {
		// Re-linking is idempotent; it reports every shared directory in the setup progress and restores a link deleted since creation.
		progress.SetSharedDirectories(d.shareWorktreeDirectories(ctx, d.worktreeSourceCheckout(ws), ws.Cwd))
	}
	env := d.workspaceProcessEnv(ws.ID, ws.Cwd)
	throttle := &setupThrottle{publish: func() {
		d.publishSetupSnapshot(ws.ID, protocol.WorkspaceSetupSnapshot{Status: protocol.SetupRunning, Detail: progress.Detail()})
	}}
	_, runErr := worktree.Run(ctx, worktree.RunOptions{
		Commands: commands,
		Cwd:      ws.Cwd,
		Env:      env,
		OnEvent: func(ev worktree.Event) {
			progress.Apply(ev)
			throttle.notify(ev.Type != worktree.EventOutput)
		},
	})
	throttle.finish()
	if runErr != nil {
		fail(runErr)
		return
	}
	d.publishSetupSnapshot(ws.ID, protocol.WorkspaceSetupSnapshot{Status: protocol.SetupCompleted, Detail: progress.Detail()})
	d.openWorktreeTerminals(ctx, ws, cfg.Terminals, env)
}

// openWorktreeTerminals opens worktree.terminals and types each command once the shell has printed its prompt (Paseo runWorktreeAutoTerminals).
func (d *Daemon) openWorktreeTerminals(ctx context.Context, ws protocol.Workspace, specs []worktree.TerminalSpec, env map[string]string) {
	for _, spec := range specs {
		if ctx.Err() != nil {
			return
		}
		title := spec.Name
		if title == "" {
			title = spec.Command
		}
		info, err := d.terminals.Create(protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Title: title}, &protocol.TerminalProfile{Env: env})
		if err != nil {
			continue
		}
		deadline := time.Now().Add(autoTerminalReadyTimeout)
		for time.Now().Before(deadline) {
			if out, err := d.terminals.Capture(info.ID); err != nil || out != "" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		_ = d.terminals.WriteInput(info.ID, []byte(spec.Command+"\r"))
	}
}

// runWorkspaceSetupRequest serves workspace.setup.run: approve blocked repository commands and run setup, or re-run setup when it is not already running.
func (d *Daemon) runWorkspaceSetupRequest(workspaceID string) (protocol.WorkspaceSetupRunResponse, error) {
	resp := protocol.WorkspaceSetupRunResponse{WorkspaceID: workspaceID}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return resp, err
	}
	if !ok || ws.Archived {
		return resp, fmt.Errorf("workspace not found: %s", workspaceID)
	}
	if _, statErr := os.Stat(ws.Cwd); statErr != nil {
		return resp, fmt.Errorf("workspace directory is missing: %s", ws.Cwd)
	}
	if err := d.assertWorkspaceAutomationAllowed(ws.ID, ws.Cwd); err != nil {
		return resp, err
	}
	if ws.SetupBlocked {
		if err := d.allowWorkspaceSetup(&ws); err != nil {
			return resp, err
		}
		resp.Allowed = true
	} else if !d.setupRunning(ws.ID) {
		// The repository commands may have changed since they were approved (a commit or pull in the worktree); a re-run must not execute commands the user never saw.
		if blocked, err := d.reblockChangedSetup(&ws); err != nil || blocked {
			return resp, err
		}
	}
	resp.Started = d.startWorkspaceSetup(ws)
	return resp, nil
}

func (d *Daemon) setupRunning(workspaceID string) bool {
	d.lifecycle.mu.Lock()
	defer d.lifecycle.mu.Unlock()
	d.lifecycle.ensure()
	_, ok := d.lifecycle.setups[workspaceID]
	return ok
}

// reblockChangedSetup puts the workspace back into the blocked state when its current repository commands are not approved for the project, and reports whether it did.
func (d *Daemon) reblockChangedSetup(ws *protocol.Workspace) (bool, error) {
	cfg, err := worktree.Load(ws.Cwd)
	if err != nil || !cfg.HasRepoCommands() {
		// An unreadable config is reported by the setup run itself as a failed snapshot.
		return false, nil
	}
	var proj *protocol.Project
	if p, ok, _ := d.store.GetProject(ws.ProjectID); ok {
		proj = &p
	}
	if projectAllowsSetup(proj, cfg.Hash()) {
		return false, nil
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.SetupBlocked = true })
	if err != nil {
		return false, err
	}
	*ws = saved
	d.publishSetupSnapshot(saved.ID, d.blockedSetupSnapshot(saved))
	return true, nil
}

// allowWorkspaceSetup records the repository command fingerprint as approved for the project and clears the workspace's block.
func (d *Daemon) allowWorkspaceSetup(ws *protocol.Workspace) error {
	cfg, err := worktree.Load(ws.Cwd)
	if err != nil {
		return err
	}
	if hash := cfg.Hash(); hash != "" {
		saved, ok, err := d.store.UpdateProject(ws.ProjectID, func(proj *protocol.Project) bool {
			if slices.Contains(proj.AllowedSetupHashes, hash) {
				return false
			}
			proj.AllowedSetupHashes = append(proj.AllowedSetupHashes, hash)
			return true
		})
		if err != nil {
			return err
		}
		if ok {
			d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
		}
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.SetupBlocked = false })
	if err != nil {
		return err
	}
	*ws = saved
	return nil
}

func (d *Daemon) workspaceSetupStatus(workspaceID string) (protocol.WorkspaceSetupStatusResponse, error) {
	resp := protocol.WorkspaceSetupStatusResponse{WorkspaceID: workspaceID}
	d.lifecycle.mu.Lock()
	d.lifecycle.ensure()
	snap, ok := d.lifecycle.snapshots[workspaceID]
	d.lifecycle.mu.Unlock()
	if ok {
		resp.Snapshot = &snap
		return resp, nil
	}
	ws, found, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return resp, err
	}
	if !found {
		return resp, fmt.Errorf("workspace %q not found", workspaceID)
	}
	if ws.SetupBlocked {
		blocked := d.blockedSetupSnapshot(ws)
		resp.Snapshot = &blocked
	}
	return resp, nil
}

// archiveWorkspace archives a workspace together with what it owns: it aborts setup, archives its sessions, kills its terminals and stops its scripts, like Paseo's archiveWorkspaceContents. When removeWorktree is set, the teardown commands and the worktree removal continue in the background so a slow teardown never blocks the caller; undo cancels them. Without force, removing a worktree that holds gitignored files the main checkout lacks (a *protocol.AtRiskLocalFilesError) or uncommitted changes (errUncommittedWorktree) is refused up front and changes nothing.
func (d *Daemon) archiveWorkspace(ws protocol.Workspace, removeWorktree, force bool) (protocol.Workspace, error) {
	if removeWorktree && !force {
		if files := d.workspaceLocalFilesAtRisk(context.Background(), ws); files.Risky() {
			return ws, &protocol.AtRiskLocalFilesError{Path: ws.Cwd, Files: files}
		}
		// The worktree of a workspace that is archived already goes on to the removal, where git refuses and the workspace keeps the reason.
		if !ws.Archived && d.workspaceUncommitted(context.Background(), ws) {
			return ws, fmt.Errorf("worktree %s has %w; commit them, or archive with force to delete them", filepath.Base(ws.Cwd), errUncommittedWorktree)
		}
	}
	return d.archiveWorkspaceContents(ws, removeWorktree, force)
}

// archiveWorkspaceContents is archiveWorkspace without the local files check, for workspace cleanup under a keep_when level that lets gitignored files go with the worktree. force still decides whether git removes a worktree with changes.
func (d *Daemon) archiveWorkspaceContents(ws protocol.Workspace, removeWorktree, force bool) (protocol.Workspace, error) {
	d.stopWorkspaceSetup(ws.ID)
	var archivedSessions []string
	for _, ag := range d.sessions.List(ws.ID, false) {
		_ = d.sessions.Abort(ag.ID)
		if _, err := d.sessions.Archive(ag.ID, true); err == nil {
			archivedSessions = append(archivedSessions, ag.ID)
		}
	}
	for _, t := range d.terminals.List(ws.ID) {
		_ = d.terminals.Kill(t.ID)
	}
	d.scripts.StopWorkspace(ws.ID)
	if ws.ArenaCheck != nil {
		d.arenaChecks.outdate(ws.ID)
	}

	// Stopping the above takes a while and changes the record itself, so the archive goes onto the record as it is now, not onto ws.
	saved, ok, err := d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
		if !cur.Archived {
			now := time.Now().UTC()
			cur.ArchivedAt = &now
		}
		cur.Archived = true
		for _, id := range archivedSessions {
			if !slices.Contains(cur.ArchivedSessionIDs, id) {
				cur.ArchivedSessionIDs = append(cur.ArchivedSessionIDs, id)
			}
		}
		cur.SnoozedUntil = nil
		// The merged pull request that archives ws is recorded with the archive, and only when that succeeds.
		if ws.AutoArchivedPRURL != "" {
			cur.AutoArchivedPRURL = ws.AutoArchivedPRURL
		}
		return true
	})
	if err != nil {
		return ws, err
	}
	if !ok {
		return ws, errors.New("workspace not found")
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	if removeWorktree && saved.OwnsWorktree() {
		d.startWorktreeRemoval(saved, force)
	}
	return saved, nil
}

// startWorktreeRemoval runs teardown then removes the worktree directory in the background, unless another active workspace still uses the directory. The workspace records why when the directory stays (WorktreeRemovalError).
func (d *Daemon) startWorktreeRemoval(ws protocol.Workspace, force bool) {
	proj, ok, err := d.store.GetProject(ws.ProjectID)
	ok = ok && err == nil
	if !ok {
		d.recordWorktreeRemoval(ws, force, errors.New("the project of this workspace is no longer in Kaji"), nil)
		return
	}
	if used, err := d.worktreeUsedByOtherWorkspace(ws); used || err != nil {
		d.recordWorktreeRemoval(ws, force, err, nil)
		return
	}
	l := &d.lifecycle
	l.mu.Lock()
	l.ensure()
	if prev := l.archives[ws.ID]; prev != nil {
		l.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	rmCtx, rmCancel := context.WithCancel(context.Background())
	op := &lifecycleOp{cancel: cancel, abort: rmCancel, done: make(chan struct{})}
	l.archives[ws.ID] = op
	l.mu.Unlock()
	release := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.archives[ws.ID] == op {
			delete(l.archives, ws.ID)
		}
	}
	go func() {
		record := func(err error) { d.recordWorktreeRemoval(ws, force, err, release) }
		defer func() {
			release()
			cancel()
			rmCancel()
			close(op.done)
		}()
		// Before this removal was registered, an undo may have brought the workspace back, or the removal before it may have ended and left its reason.
		if cur, ok, _ := d.store.GetWorkspace(ws.ID); ok {
			if !cur.Archived {
				op.undone = true
				return
			}
			ws = cur
		}
		// The teardown of a worktree already half deleted has run, and would miss files now.
		partial := partlyRemoved(ws)
		if !partial {
			err := d.runWorktreeTeardown(ctx, ws, &proj)
			if ctx.Err() != nil {
				l.mu.Lock()
				stopping := l.stopping
				l.mu.Unlock()
				if !stopping {
					op.undone = true
					return
				}
				err = errors.New("the daemon stopped before it deleted the worktree")
			}
			if err != nil {
				record(err)
				return
			}
		}
		// Another workspace may have opened the directory while the teardown ran.
		if used, err := d.worktreeUsedByOtherWorkspace(ws); used || err != nil {
			record(err)
			return
		}
		// Removing the directory is the point of no return, as in Paseo: cancelling it midway would leave a half-deleted checkout. Undo waits for it and recreates the worktree instead.
		rmCtx, timeoutCancel := context.WithTimeout(rmCtx, worktreeRemovalTimeout)
		defer timeoutCancel()
		if len(ws.RepositoryWorktrees) > 0 {
			record(d.removeFolderWorktrees(rmCtx, ws, force))
			return
		}
		if partial {
			record(d.git.FinishWorktreeRemoval(rmCtx, proj.Path, ws.Cwd, force))
			return
		}
		record(d.removeWorktreeWithPlugins(rmCtx, proj.Path, ws.Cwd, force))
	}()
}

// recordWorktreeRemoval keeps err, why the worktree of the archived workspace ws was not deleted, on the workspace, or takes the last reason away when err is nil or nothing is left on disk. It announces the workspace either way, so clients inspect recovery again. release runs before that, when it is not nil: a retry that answers the announcement must not find this removal still registered, which would drop it.
func (d *Daemon) recordWorktreeRemoval(ws protocol.Workspace, force bool, err error, release func()) {
	var failure *protocol.WorktreeRemovalError
	if err != nil && isDir(ws.Cwd) {
		var partial *git.PartialRemovalError
		failure = &protocol.WorktreeRemovalError{Message: err.Error(), Partial: errors.As(err, &partial), Force: force, At: time.Now().UTC()}
		d.logger().Warn("worktree of an archived workspace not deleted", "workspace", ws.ID, "path", ws.Cwd, "partial", failure.Partial, "err", err)
	}
	cur, _, storeErr := d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
		if !cur.Archived || failure == nil && cur.WorktreeRemovalError == nil {
			return false
		}
		cur.WorktreeRemovalError = failure
		return true
	})
	if storeErr != nil {
		d.logger().Warn("worktree removal not recorded", "workspace", ws.ID, "err", storeErr)
	}
	if release != nil {
		release()
	}
	if cur.ID != "" {
		d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, cur)
	}
}

// worktreeUsedByOtherWorkspace reports whether another active workspace still uses ws's directory, in which case archiving ws keeps the worktree on disk. After an error nobody knows, and the worktree stays too.
func (d *Daemon) worktreeUsedByOtherWorkspace(ws protocol.Workspace) (bool, error) {
	active, unreadable, err := d.store.ScanWorkspaces(false)
	if err != nil {
		return false, fmt.Errorf("could not tell whether another workspace uses %s: %w", ws.Cwd, err)
	}
	for _, other := range active {
		if other.ID != ws.ID && usesFolder(other.Cwd, ws) {
			return true, nil
		}
	}
	for _, other := range unreadable {
		if other.ID != ws.ID && usesFolder(other.Cwd, ws) {
			return true, nil
		}
	}
	return false, nil
}

// worktreeMayGo reports whether archiving ws may delete its directory, so that what would be lost has to be looked for. When nobody knows who uses the directory it is looked for as well, although the removal keeps the directory then.
func (d *Daemon) worktreeMayGo(ws protocol.Workspace) bool {
	used, err := d.worktreeUsedByOtherWorkspace(ws)
	return err != nil || !used
}

// runWorktreeTeardown runs worktree.teardown under one deadline (teardownTimeoutMs, default 1 minute). An error, when teardown failed or timed out, keeps the worktree on disk as in Paseo. Repository commands that were never allowed are skipped.
func (d *Daemon) runWorktreeTeardown(ctx context.Context, ws protocol.Workspace, proj *protocol.Project) error {
	if _, err := os.Stat(ws.Cwd); err != nil || len(ws.RepositoryWorktrees) > 0 {
		return nil
	}
	cfg, err := worktree.Load(ws.Cwd)
	if err != nil {
		return err
	}
	if len(cfg.Teardown) == 0 || ws.SetupBlocked || !projectAllowsSetup(proj, cfg.Hash()) {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, cfg.TeardownTimeout)
	defer cancel()
	_, err = worktree.Run(tctx, worktree.RunOptions{Commands: cfg.Teardown, Cwd: ws.Cwd, Env: d.workspaceProcessEnv(ws.ID, ws.Cwd)})
	if err != nil {
		return fmt.Errorf("teardown %w", err)
	}
	return nil
}

// cancelWorktreeRemoval stops an in-flight archive teardown/removal and waits for it, so undo never races the directory deletion.
func (d *Daemon) cancelWorktreeRemoval(workspaceID string) {
	d.lifecycle.mu.Lock()
	d.lifecycle.ensure()
	op := d.lifecycle.archives[workspaceID]
	d.lifecycle.mu.Unlock()
	if op != nil {
		op.cancel()
		<-op.done
	}
}

// inspectWorkspaceRecovery reports whether a workspace can be unarchived or needs its worktree recreated (Paseo workspace-recovery-service inspect). Unlike Paseo it also offers restore for an active worktree workspace whose directory was deleted outside Kaji.
func (d *Daemon) inspectWorkspaceRecovery(workspaceID string) (protocol.WorkspaceRecoveryState, *protocol.Workspace) {
	unavailable := func(reason, msg string) protocol.WorkspaceRecoveryState {
		return protocol.WorkspaceRecoveryState{Kind: protocol.RecoveryKindUnavailable, WorkspaceID: workspaceID, Reason: reason, Message: msg}
	}
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil || !ok {
		return unavailable("workspace_not_found", "This workspace is no longer known to the host."), nil
	}
	dirExists := isDir(ws.Cwd)
	if !ws.Archived && dirExists {
		return unavailable("workspace_not_archived", "This workspace is not archived."), &ws
	}
	recoverable := func(action protocol.WorkspaceRecoveryAction) protocol.WorkspaceRecoveryState {
		return protocol.WorkspaceRecoveryState{Kind: protocol.RecoveryKindRecoverable, WorkspaceID: ws.ID, WorkspaceName: ws.Title, Action: action, Branch: ws.Branch, WorktreeRemovalError: ws.WorktreeRemovalError}
	}
	if dirExists && !partlyRemoved(ws) {
		return recoverable(protocol.RecoveryUnarchive), &ws
	}
	if !ws.OwnsWorktree() {
		return unavailable("workspace_directory_missing", "The workspace directory no longer exists and cannot be recreated."), &ws
	}
	proj, pok, _ := d.store.GetProject(ws.ProjectID)
	if !pok {
		return unavailable("project_not_found", "The project for this workspace no longer exists."), &ws
	}
	source := ws.OriginalWorkDir
	if source == "" {
		source = proj.Path
	}
	if !isDir(source) {
		return unavailable("project_directory_missing", "The source repository needed to restore this worktree no longer exists."), &ws
	}
	return recoverable(protocol.RecoveryRestore), &ws
}

// restoreWorkspaceRecovery recreates a missing or partly deleted worktree on its branch when needed, then unarchives the workspace and the sessions archive took down.
func (d *Daemon) restoreWorkspaceRecovery(ctx context.Context, workspaceID string) (protocol.WorkspaceRecoveryRestoreResponse, error) {
	resp := protocol.WorkspaceRecoveryRestoreResponse{WorkspaceID: workspaceID}
	d.cancelWorktreeRemoval(workspaceID)
	state, ws := d.inspectWorkspaceRecovery(workspaceID)
	if state.Kind != protocol.RecoveryKindRecoverable || ws == nil {
		return resp, errors.New(state.Message)
	}
	resp.Action = state.Action
	if state.Action == protocol.RecoveryRestore {
		if err := d.recreateWorktree(ctx, *ws); err != nil {
			return resp, err
		}
	}
	saved, err := d.unarchiveWorkspaceRecord(*ws)
	if err != nil {
		return resp, err
	}
	resp.Workspace = saved
	return resp, nil
}

// undoArchiveWorkspace cancels an in-flight archive teardown, recreates the worktree if it was already removed or partly deleted, and unarchives the workspace and its sessions.
func (d *Daemon) undoArchiveWorkspace(ctx context.Context, workspaceID string) (protocol.Workspace, error) {
	d.cancelWorktreeRemoval(workspaceID)
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil || !ok {
		return protocol.Workspace{}, errors.New("workspace not found")
	}
	if !ws.Archived {
		return ws, nil
	}
	if ws.OwnsWorktree() && (!isDir(ws.Cwd) || partlyRemoved(ws)) {
		if err := d.recreateWorktree(ctx, ws); err != nil {
			return ws, err
		}
	}
	return d.unarchiveWorkspaceRecord(ws)
}

// partlyRemoved reports whether files of the archived worktree workspace ws may be gone because a deletion of its worktree broke off. What is left is not whole, and usually no worktree to git any more.
func partlyRemoved(ws protocol.Workspace) bool {
	return ws.WorktreeRemovalError != nil && ws.WorktreeRemovalError.Partial
}

// recreateWorktree prunes the stale registration and adds the worktree back at its original path, on its branch when it still exists or as a new branch from the base otherwise. What a deletion that broke off left there is kept and completed.
func (d *Daemon) recreateWorktree(ctx context.Context, ws protocol.Workspace) error {
	source := d.worktreeSourceCheckout(ws)
	if source == "" {
		return errors.New("the source repository needed to restore this worktree no longer exists")
	}
	if len(ws.RepositoryWorktrees) > 0 {
		return d.recreateFolderWorktrees(ctx, ws)
	}
	branch := ws.Branch
	if branch == "" {
		branch = "restored/" + ws.ID
	}
	var err error
	if isDir(ws.Cwd) {
		err = d.git.RestorePartialWorktree(ctx, source, branch, ws.BaseBranch, ws.Cwd)
	} else {
		_ = d.git.PruneWorktrees(ctx, source)
		_, err = d.git.CreateWorktree(ctx, source, branch, ws.BaseBranch, ws.Cwd)
	}
	if err != nil {
		return fmt.Errorf("restore worktree: %w", err)
	}
	if d.watcher != nil {
		d.watcher.Watch(ws.Cwd)
	}
	return nil
}

// unarchiveWorkspaceRecord makes ws active again together with the sessions archived with it. Recreating the worktree and restoring the sessions takes a while, so only its own fields go onto the record as it is now, and a workspace archived or restored since ws was read stays as it is.
func (d *Daemon) unarchiveWorkspaceRecord(ws protocol.Workspace) (protocol.Workspace, error) {
	for _, sessionID := range ws.ArchivedSessionIDs {
		_, _ = d.sessions.Archive(sessionID, false)
	}
	saved, ok, err := d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
		if cur.Archived != ws.Archived {
			return false
		}
		cur.Archived = false
		cur.ArchivedAt = nil
		cur.ArchivedSessionIDs = nil
		cur.SnoozedUntil = nil
		cur.WorktreeRemovalError = nil
		return true
	})
	if err != nil {
		return ws, err
	}
	if !ok {
		if saved.ID == "" {
			return ws, errors.New("workspace not found")
		}
		return saved, nil
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return saved, nil
}

func isDir(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// configureServiceBindHost exports HOST=127.0.0.1 to service scripts when the daemon listens on loopback, and 0.0.0.0 otherwise.
func (d *Daemon) configureServiceBindHost() {
	host, _, err := net.SplitHostPort(d.listenAddr)
	if err != nil {
		host = d.listenAddr
	}
	d.scripts.SetServiceBindHost(worktree.ResolveServiceBindHost(host))
}
