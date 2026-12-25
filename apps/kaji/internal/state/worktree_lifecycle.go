package state

import (
	"context"
	"time"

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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		resp, err := cl.RestoreWorkspace(ctx, workspaceID)
		s.Scope.Post(func() {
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
