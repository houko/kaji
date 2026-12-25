package state

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SelectedWorkspaceSetup returns the selected workspace's latest worktree setup snapshot (tracked), or nil when setup never ran.
func (s *AppState) SelectedWorkspaceSetup() *protocol.WorkspaceSetupSnapshot {
	id := s.SelectedWorkspaceID.Get()
	if id == "" {
		return nil
	}
	snap, ok := s.WorkspaceSetups.Get()[id]
	if !ok {
		return nil
	}
	return &snap
}

// SelectedWorkspaceRecovery returns the selected workspace's recovery state (tracked) when it is archived or its directory is missing.
func (s *AppState) SelectedWorkspaceRecovery() *protocol.WorkspaceRecoveryState {
	id := s.SelectedWorkspaceID.Get()
	if id == "" {
		return nil
	}
	st, ok := s.WorkspaceRecovery.Get()[id]
	if !ok {
		return nil
	}
	return &st
}

func (s *AppState) setWorkspaceSetup(workspaceID string, snap protocol.WorkspaceSetupSnapshot) {
	next := make(map[string]protocol.WorkspaceSetupSnapshot, len(s.WorkspaceSetups.GetUntracked())+1)
	for k, v := range s.WorkspaceSetups.GetUntracked() {
		next[k] = v
	}
	next[workspaceID] = snap
	s.WorkspaceSetups.Set(next)
}

func (s *AppState) setWorkspaceRecovery(workspaceID string, st *protocol.WorkspaceRecoveryState) {
	next := make(map[string]protocol.WorkspaceRecoveryState, len(s.WorkspaceRecovery.GetUntracked())+1)
	for k, v := range s.WorkspaceRecovery.GetUntracked() {
		next[k] = v
	}
	if st == nil {
		delete(next, workspaceID)
	} else {
		next[workspaceID] = *st
	}
	s.WorkspaceRecovery.Set(next)
}

// RefreshWorkspaceLifecycle loads the setup snapshot and recovery state of a workspace from the daemon.
func (s *AppState) RefreshWorkspaceLifecycle(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		setup, setupErr := cl.WorkspaceSetupStatus(ctx, workspaceID)
		recovery, recErr := cl.InspectWorkspaceRecovery(ctx, workspaceID)
		s.Scope.Post(func() {
			if setupErr == nil && setup.Snapshot != nil {
				s.setWorkspaceSetup(workspaceID, *setup.Snapshot)
			}
			if recErr == nil {
				s.applyRecoveryState(workspaceID, recovery)
			}
		})
	}()
}

// applyRecoveryState keeps only states that need the user's attention; a healthy active workspace reports workspace_not_archived and clears the banner.
func (s *AppState) applyRecoveryState(workspaceID string, st protocol.WorkspaceRecoveryState) {
	if st.Kind == protocol.RecoveryKindUnavailable && st.Reason == "workspace_not_archived" {
		s.setWorkspaceRecovery(workspaceID, nil)
		return
	}
	s.setWorkspaceRecovery(workspaceID, &st)
}

// refreshSelectedWorkspaceRecovery re-inspects recovery when the selected workspace changes on the host (archived, restored, worktree removed).
func (s *AppState) refreshSelectedWorkspaceRecovery(workspaceID string) {
	if workspaceID == "" || s.SelectedWorkspaceID.GetUntracked() != workspaceID {
		return
	}
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := cl.InspectWorkspaceRecovery(ctx, workspaceID)
		if err != nil {
			return
		}
		s.Scope.Post(func() { s.applyRecoveryState(workspaceID, st) })
	}()
}

// RunWorkspaceSetup allows blocked repository setup commands and runs, or re-runs, the workspace's worktree setup.
func (s *AppState) RunWorkspaceSetup(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := cl.RunWorkspaceSetup(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// RestoreWorkspace recreates a missing worktree when needed and unarchives the workspace with its sessions.
func (s *AppState) RestoreWorkspace(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	done := s.sayRestoring(workspaceID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
		defer cancel()
		resp, err := cl.RestoreWorkspace(ctx, workspaceID)
		s.Scope.Post(func() {
			done()
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(resp.Workspace)
			s.setWorkspaceRecovery(workspaceID, nil)
			if s.SelectedWorkspaceID.GetUntracked() == workspaceID {
				s.RefreshWorkspaceSurface(resp.Workspace.ID, resp.Workspace.Cwd, resp.Workspace.BaseBranch)
			}
		})
	}()
}

// restoreTimeout is how long restoring an archived workspace may take: the host first lets a deletion of its worktree that has begun come to its end, then checks the worktree out again.
const restoreTimeout = protocol.WorktreeTimeout

// sayRestoring tells that workspace id is being restored when that takes more than a moment, until the func it returns is called.
func (s *AppState) sayRestoring(id string) (done func()) {
	w := s.workspaceByID(id)
	if w == nil {
		return func() {}
	}
	toast := "workspace-restoring-" + id
	stop := s.Scope.AfterFunc(time.Second, func() {
		s.Toasts.Show(ui.ToastContent{ID: toast, Type: ui.ToastInfo, Title: locales.WorkspaceRestoring(s.Scope, w.Title), Duration: -1})
	})
	return func() {
		stop()
		s.Toasts.Dismiss(toast)
	}
}

func worktreeRemovalToast(id string) string { return "worktree-removal-" + id }

// noteWorktreeRemoval tells that the host could not delete the worktree of the archived workspace now, once for each failure, and takes it back when the worktree is gone or the workspace restored. prev is the workspace as it was known before, nil when it was not.
func (s *AppState) noteWorktreeRemoval(prev *protocol.Workspace, now protocol.Workspace) {
	failure := now.WorktreeRemovalError
	if failure == nil && (prev == nil || prev.WorktreeRemovalError == nil) {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	key := hostDraftKey(host, now.ID)
	told := maps.Clone(s.Shell.removalsTold.GetUntracked())
	if failure == nil {
		delete(told, key)
		_ = s.Shell.removalsTold.Set(told)
		s.Toasts.Dismiss(worktreeRemovalToast(now.ID))
		if !now.Archived && prev.WorktreeRemovalError.Partial {
			s.Toasts.Show(ui.ToastContent{Type: ui.ToastWarning, Title: locales.WorkspaceRestoredPartial(s.Scope, now.Title), Duration: removalNoticeDuration})
		}
		return
	}
	at := failure.At.Format(time.RFC3339Nano)
	if told[key] == at {
		return
	}
	if told == nil {
		told = map[string]string{}
	}
	told[key] = at
	_ = s.Shell.removalsTold.Set(told)
	s.showWorktreeRemovalFailure(host, now, *failure)
}

// removalNoticeDuration gives the notices about a worktree that was not deleted, which come long after the archive, time to be read.
const removalNoticeDuration = 20 * time.Second

// showWorktreeRemovalFailure says why the worktree of the archived workspace w of host is still on disk, and offers to try again and, on the device that has it, to show it.
func (s *AppState) showWorktreeRemovalFailure(host string, w protocol.Workspace, failure protocol.WorktreeRemovalError) {
	reason := removalReason(failure.Message)
	if failure.Partial {
		reason = locales.WorktreeRemovalPartial(s.Scope) + "\n" + reason
	}
	toast := ui.ToastContent{
		ID:          worktreeRemovalToast(w.ID),
		Type:        ui.ToastError,
		Title:       locales.WorktreeRemovalFailed(s.Scope, w.Title),
		Description: reason,
		Duration:    removalNoticeDuration,
		Action:      locales.CleanupRetry(s.Scope),
		OnAction:    func() { s.retryWorktreeRemoval(host, w, failure.Force) },
	}
	if host == s.ActiveHostID.GetUntracked() && s.FilesOnThisDevice() {
		toast.Trailing = ui.Button{
			TestID:   "worktree-removal-reveal",
			TextFunc: func() string { return locales.ShellRevealInFiles(s.Scope) },
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			OnPress: func() {
				s.Scope.RevealFile(w.Cwd, func(err error) {
					if err != nil {
						s.NotifyError(locales.ExplorerRevealFailed(s.Scope, filepath.Base(w.Cwd), err.Error()))
					}
				})
			},
		}
	}
	s.Toasts.Show(toast)
}

// removalReason is message short enough for a toast: the first line names what failed, the last ones say how. A long command in the first line is cut, so that what it said stays in view.
func removalReason(message string) string {
	lines := strings.Split(strings.TrimSpace(message), "\n")
	if len(lines) > 4 {
		lines = slices.Concat(lines[:1], []string{"…"}, lines[len(lines)-2:])
	}
	if len(lines) > 1 {
		lines[0] = clipRunes(lines[0], 60)
	}
	return clipRunes(strings.Join(lines, "\n"), 300)
}

// retryWorktreeRemoval has host delete the worktree of the archived workspace w again, uncommitted work included when force is set.
func (s *AppState) retryWorktreeRemoval(host string, w protocol.Workspace, force bool) {
	cl := s.Client()
	if cl == nil || s.ActiveHostID.GetUntracked() != host {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	s.NotifyInfo(locales.WorktreeRemovalRunning(s.Scope, w.Title))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), archiveTimeout)
		defer cancel()
		if _, err := cl.ArchiveWorkspace(ctx, w.ID, true, force); err != nil {
			s.Scope.Post(func() {
				s.showWorktreeRemovalFailure(host, w, protocol.WorktreeRemovalError{Message: err.Error(), Force: force})
			})
		}
	}()
}
