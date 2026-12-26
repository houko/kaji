//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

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

// checkNewSharedPaths refuses shared paths that could never be linked. One stored earlier does not block other changes of the project.
func (d *Daemon) checkNewSharedPaths(p protocol.Project) error {
	old, _, err := d.store.GetProject(p.ID)
	if err != nil {
		return err
	}
	for _, path := range p.SharedPaths {
		if strings.TrimSpace(path) != "" && !git.ValidSharedPath(path) && !slices.Contains(old.SharedPaths, path) {
			return fmt.Errorf("shared path %q must name a folder inside the main checkout", path)
		}
	}
	return nil
}

// unlinkedSharedPaths names the shared paths of a project that a worktree made now would get no link to, with the reason.
func (d *Daemon) unlinkedSharedPaths(ctx context.Context, p protocol.Project) []protocol.WorktreeSharedDirectory {
	main, isRepo := d.git.MainRepoRoot(ctx, p.Path)
	if !isRepo {
		main = p.Path
	}
	var out []protocol.WorktreeSharedDirectory
	for _, path := range p.SharedPaths {
		// Outside a repository nothing is ignored, but it may become one.
		if reason := d.git.SharedDirectorySkipReason(ctx, main, path); reason != "" && (isRepo || reason != protocol.SharedDirSkipFailed) {
			out = append(out, protocol.WorktreeSharedDirectory{Path: path, Reason: reason})
		}
	}
	return out
}

// removableWorktree returns the main checkout of ws when removing its worktree would delete files. Other kinds, worktrees already gone from disk, worktrees another active workspace still uses (startWorktreeRemoval keeps those), and what git left of one it has already given up have nothing to lose.
func (d *Daemon) removableWorktree(ctx context.Context, ws protocol.Workspace) (main string, ok bool) {
	if ws.Kind != protocol.WorkspaceKindWorktree {
		return "", false
	}
	if _, err := os.Stat(ws.Cwd); err != nil {
		return "", false
	}
	if d.worktreeUsedByOtherWorkspace(ws) {
		return "", false
	}
	if ws.WorktreeRemovalError != nil && ws.WorktreeRemovalError.Partial && git.WorktreeForgotten(ws.Cwd) {
		return "", false
	}
	if main, ok = d.git.MainRepoRoot(ctx, ws.Cwd); !ok {
		main = d.worktreeSourceCheckout(ws)
	}
	return main, true
}

// workspaceUncommitted reports whether removing the workspace's worktree would lose uncommitted changes, which git refuses without force.
func (d *Daemon) workspaceUncommitted(ctx context.Context, ws protocol.Workspace) bool {
	if len(ws.RepositoryWorktrees) > 0 {
		return d.folderUncommitted(ctx, ws) != ""
	}
	main, ok := d.removableWorktree(ctx, ws)
	if !ok {
		return false
	}
	// When git cannot tell, the removal itself fails and reports why.
	dirty, err := d.git.WorktreeDirty(ctx, ws.Cwd, main)
	return err == nil && dirty
}

// workspaceLocalFilesAtRisk checks a worktree workspace for gitignored files that removing its directory would lose.
func (d *Daemon) workspaceLocalFilesAtRisk(ctx context.Context, ws protocol.Workspace) protocol.AtRiskLocalFiles {
	if len(ws.RepositoryWorktrees) > 0 {
		return d.folderFilesAtRisk(ctx, ws)
	}
	main, ok := d.removableWorktree(ctx, ws)
	if !ok {
		return protocol.AtRiskLocalFiles{}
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
	if len(ws.RepositoryWorktrees) > 0 {
		return protocol.WorkspaceArchiveInspection{WorkspaceID: ws.ID, LocalFiles: d.folderFilesAtRisk(ctx, ws), UncommittedChanges: d.folderUncommitted(ctx, ws) != ""}, nil
	}
	main, removable := d.removableWorktree(ctx, ws)
	if !removable {
		return protocol.WorkspaceArchiveInspection{WorkspaceID: ws.ID}, nil
	}
	var (
		localFiles protocol.AtRiskLocalFiles
		dirty      bool
		dirtyErr   error
		wg         sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		dirty, dirtyErr = d.git.WorktreeDirty(ctx, ws.Cwd, main)
	}()
	localFiles = d.git.AtRiskLocalFiles(ctx, ws.Cwd, main)
	wg.Wait()
	return protocol.WorkspaceArchiveInspection{
		WorkspaceID:        ws.ID,
		LocalFiles:         localFiles,
		UncommittedChanges: dirtyErr == nil && dirty,
	}, nil
}
