//go:build !js

package server

import (
	"context"
	"fmt"
	"os"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shareWorktreeDirectories links the main checkout's shared directories into a new worktree: the repository's worktree.sharedDirectories plus the project's SharedPaths. The repository list is read from the main checkout, like .worktreeinclude, never from the new worktree: shared directories need no command approval, so a branch checked out from an untrusted fork must not choose which of the main checkout's directories it gets write access to.
func (d *Daemon) shareWorktreeDirectories(ctx context.Context, repoRoot, wtDir string) []protocol.WorktreeSharedDirectory {
	main, ok := d.git.MainRepoRoot(ctx, wtDir)
	if !ok {
		return nil
	}
	var entries []string
	if cfg, err := worktree.Load(main); err == nil {
		entries = append(entries, cfg.SharedDirectories...)
	}
	if proj, ok := d.projectForCheckout(repoRoot, main); ok {
		entries = append(entries, proj.SharedPaths...)
	}
	return d.git.LinkSharedDirectories(ctx, main, wtDir, entries)
}

// projectForCheckout finds the project registered for a repository root, by its stored path first and then by resolving symlinks.
func (d *Daemon) projectForCheckout(paths ...string) (protocol.Project, bool) {
	for _, p := range paths {
		if proj, ok, _ := d.store.FindProjectByPath(p); ok {
			return proj, true
		}
	}
	list, err := d.store.ListProjects()
	if err != nil {
		return protocol.Project{}, false
	}
	for _, proj := range list {
		for _, p := range paths {
			if p != "" && sameCheckout(proj.Path, p) {
				return proj, true
			}
		}
	}
	return protocol.Project{}, false
}

// workspaceLocalFilesAtRisk checks a worktree workspace for gitignored files that removing its directory would lose. Other kinds, worktrees already gone from disk, worktrees another active workspace still uses (startWorktreeRemoval keeps those), and what git left of one it has already given up have nothing at risk.
func (d *Daemon) workspaceLocalFilesAtRisk(ctx context.Context, ws protocol.Workspace) protocol.AtRiskLocalFiles {
	if ws.Kind != protocol.WorkspaceKindWorktree {
		return protocol.AtRiskLocalFiles{}
	}
	if _, err := os.Stat(ws.Cwd); err != nil {
		return protocol.AtRiskLocalFiles{}
	}
	if d.worktreeUsedByOtherWorkspace(ws) {
		return protocol.AtRiskLocalFiles{}
	}
	if ws.WorktreeRemovalError != nil && ws.WorktreeRemovalError.Partial && git.WorktreeForgotten(ws.Cwd) {
		return protocol.AtRiskLocalFiles{}
	}
	main, ok := d.git.MainRepoRoot(ctx, ws.Cwd)
	if !ok {
		main = d.worktreeSourceCheckout(ws)
	}
	return d.git.AtRiskLocalFiles(ctx, ws.Cwd, main)
}

// inspectWorkspaceArchive serves workspace.archive.inspect, which clients call before archiving so the confirmation can name the local files at risk.
func (d *Daemon) inspectWorkspaceArchive(ctx context.Context, workspaceID string) (protocol.WorkspaceArchiveInspection, error) {
	ws, ok, err := d.store.GetWorkspace(workspaceID)
	if err != nil {
		return protocol.WorkspaceArchiveInspection{}, err
	}
	if !ok {
		return protocol.WorkspaceArchiveInspection{}, fmt.Errorf("workspace not found: %s", workspaceID)
	}
	return protocol.WorkspaceArchiveInspection{WorkspaceID: ws.ID, LocalFiles: d.workspaceLocalFilesAtRisk(ctx, ws)}, nil
}
