//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// folderWorktreeJobs is how many repositories of a folder are worked on at the same time. Each may fetch its base branch first.
const folderWorktreeJobs = 4

// folderWorktreeSources returns the repositories below folder, which is none itself, that a new workspace gets a worktree of each of. A pull request, another branch or an arena belongs to one repository, so there the folder is refused.
func (d *Daemon) folderWorktreeSources(ctx context.Context, folder string, req protocol.CreateWorkspaceRequest, groupID string) ([]string, error) {
	one := groupID != "" || req.CheckoutSource != nil || req.PRNumber > 0 || strings.TrimSpace(req.RefName) != "" || req.WorktreeAction == protocol.WorktreeActionCheckout
	if one {
		return nil, notARepository(folder)
	}
	repos, err := d.git.FolderWorktreeSources(ctx, folder)
	if err == nil && len(repos) == 0 {
		err = notARepository(folder)
	}
	return repos, err
}

// createFolderWorktrees makes a folder with a worktree of each of the repositories repos of folder, all on one branch, and a copy of what lies beside them. A repository without the base branch of the request starts from its own default branch. When one cannot be made, the others and their new branches go again.
func (d *Daemon) createFolderWorktrees(ctx context.Context, folder string, repos []string, req protocol.CreateWorkspaceRequest) (dir, branch string, err error) {
	if branch = strings.TrimSpace(req.BranchName); branch == "" {
		branch = git.AutoBranchName(nonEmptyStr(req.Title, req.InitialPrompt))
	}
	slug := strings.TrimSpace(req.WorktreeSlug)
	if slug == "" {
		slug = branch
	}
	dir = d.git.WorktreeDir(folder, slug)
	if _, err := os.Lstat(dir); err == nil {
		return "", "", creationRejectedError{fmt.Errorf("the folder %s already exists", dir)}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", creationRejectedError{err}
	}
	var mu sync.Mutex
	var undo []func(context.Context) error
	var g errgroup.Group
	g.SetLimit(folderWorktreeJobs)
	errs := make([]error, len(repos))
	for i, rel := range repos {
		g.Go(func() error {
			repo, wt := filepath.Join(folder, filepath.FromSlash(rel)), filepath.Join(dir, filepath.FromSlash(rel))
			had := d.git.LocalBranchExists(ctx, repo, branch)
			base := d.folderBaseBranch(ctx, repo, req.BaseBranch)
			if _, err := d.git.CreateWorktree(ctx, repo, branch, base, wt); err != nil {
				errs[i] = fmt.Errorf("%s: %w", rel, err)
				return nil
			}
			mu.Lock()
			undo = append(undo, func(ctx context.Context) error {
				err := d.git.RemoveWorktree(ctx, repo, wt, true)
				if err == nil && !had {
					err = d.git.ForceDeleteBranch(ctx, repo, branch)
				}
				return err
			})
			mu.Unlock()
			d.runWorktreeSetup(ctx, repo, wt, branch, base)
			return nil
		})
	}
	_ = g.Wait()
	err = errors.Join(errs...)
	if err == nil {
		var left []string
		if left, err = d.git.CopyBeside(ctx, folder, dir, repos); len(left) > 0 {
			d.logger().Info("not copied into the new folder of worktrees: too large, or holds a repository", "folder", dir, "left", left)
		}
	}
	if err != nil {
		clean := context.WithoutCancel(ctx)
		var failed error
		for _, f := range undo {
			failed = errors.Join(failed, f(clean))
		}
		if failed == nil {
			failed = os.RemoveAll(dir)
		}
		if failed != nil {
			return "", "", errors.Join(err, fmt.Errorf("something may be left in %s: %w", dir, failed))
		}
		return "", "", creationRejectedError{err}
	}
	for _, rel := range repos {
		repo, wt := filepath.Join(folder, filepath.FromSlash(rel)), filepath.Join(dir, filepath.FromSlash(rel))
		d.dispatchWorkflowHook(hookWorktreeCreated, wt, map[string]string{"repoRoot": repo, "worktreeDir": wt, "branch": branch, "baseBranch": d.folderBaseBranch(ctx, repo, req.BaseBranch)})
	}
	return dir, branch, nil
}

// folderBaseBranch is the branch a worktree of repo starts from: base when repo has it, else its default branch.
func (d *Daemon) folderBaseBranch(ctx context.Context, repo, base string) string {
	if base != "" && d.git.HasBranch(ctx, repo, base) {
		return base
	}
	return d.git.DefaultBranch(ctx, repo)
}

// usesFolder reports whether a workspace at cwd keeps the folder of ws from being deleted. A repository in a folder of worktrees can be a workspace of its own.
func usesFolder(cwd string, ws protocol.Workspace) bool {
	if samePath(cwd, ws.Cwd) {
		return true
	}
	if len(ws.RepositoryWorktrees) == 0 || cwd == "" {
		return false
	}
	rel, err := filepath.Rel(ws.Cwd, cwd)
	return err == nil && filepath.IsLocal(rel)
}

// folderRemovable reports whether archiving ws can delete its folder of worktrees at all.
func (d *Daemon) folderRemovable(ws protocol.Workspace) bool {
	return isDir(ws.Cwd) && d.worktreeMayGo(ws)
}

// folderUncommitted names the first repository in the folder of ws whose worktree has changes that are not committed, or that git cannot tell of. What a deletion that broke off left does not count.
func (d *Daemon) folderUncommitted(ctx context.Context, ws protocol.Workspace) string {
	if !d.folderRemovable(ws) {
		return ""
	}
	for _, rel := range ws.RepositoryWorktrees {
		wt := filepath.Join(ws.Cwd, filepath.FromSlash(rel))
		if !isDir(wt) || partlyRemoved(ws) && git.WorktreeForgotten(wt) {
			continue
		}
		if dirty, err := d.git.WorktreeDirty(ctx, wt, filepath.Join(ws.OriginalWorkDir, filepath.FromSlash(rel))); err != nil || dirty {
			return rel
		}
	}
	return ""
}

// folderFilesAtRisk lists the files that go with the folder of ws and exist nowhere else: those git ignores in its worktrees, and what lies beside them.
func (d *Daemon) folderFilesAtRisk(ctx context.Context, ws protocol.Workspace) protocol.AtRiskLocalFiles {
	if !d.folderRemovable(ws) {
		return protocol.AtRiskLocalFiles{}
	}
	out := d.git.BesideAtRisk(ctx, ws.Cwd, ws.OriginalWorkDir, ws.RepositoryWorktrees)
	for _, rel := range ws.RepositoryWorktrees {
		wt := filepath.Join(ws.Cwd, filepath.FromSlash(rel))
		if !isDir(wt) || partlyRemoved(ws) && git.WorktreeForgotten(wt) {
			continue
		}
		out = git.BelowAtRisk(out, rel, d.git.AtRiskLocalFiles(ctx, wt, filepath.Join(ws.OriginalWorkDir, filepath.FromSlash(rel))))
	}
	return out
}

// removeFolderWorktrees deletes the folder of the archived workspace ws with the worktrees in it; their branches stay. Without force nothing goes while any of them has changes, because git would refuse only that one. It keeps the folder, with force too, when another workspace has come to use it since the archive.
func (d *Daemon) removeFolderWorktrees(ctx context.Context, ws protocol.Workspace, force bool) error {
	if ws.OriginalWorkDir == "" || usesFolder(ws.OriginalWorkDir, ws) {
		return fmt.Errorf("%s is not a folder that Kaji made for this workspace", ws.Cwd)
	}
	begun := partlyRemoved(ws)
	fail := func(err error) error {
		var partial *git.PartialRemovalError
		if begun && !errors.As(err, &partial) {
			return &git.PartialRemovalError{Err: err}
		}
		return err
	}
	if !force {
		if rel := d.folderUncommitted(ctx, ws); rel != "" {
			return fail(fmt.Errorf("%s has %w; commit them, or archive with force to delete them", rel, errUncommittedWorktree))
		}
		if files := d.folderFilesAtRisk(ctx, ws); files.Risky() {
			return fail(&protocol.AtRiskLocalFilesError{Path: ws.Cwd, Files: files})
		}
	}
	// The checks above find nothing at risk in a folder that is in use, so this one has the last word.
	if used, err := d.worktreeUsedByOtherWorkspace(ws); err != nil {
		return fail(err)
	} else if used {
		return nil
	}
	for _, rel := range ws.RepositoryWorktrees {
		repo, wt := filepath.Join(ws.OriginalWorkDir, filepath.FromSlash(rel)), filepath.Join(ws.Cwd, filepath.FromSlash(rel))
		var err error
		switch {
		case !isDir(wt):
			err = d.git.PruneWorktrees(ctx, repo)
		case partlyRemoved(ws) && git.WorktreeForgotten(wt):
			err = d.git.FinishWorktreeRemoval(ctx, repo, wt, force)
		default:
			err = d.git.RemoveWorktree(ctx, repo, wt, force)
		}
		if err != nil {
			return fail(fmt.Errorf("%s: %w", rel, err))
		}
		begun = true
	}
	if err := os.RemoveAll(ws.Cwd); err != nil {
		return fail(err)
	}
	return nil
}

// recreateFolderWorktrees makes the folder of worktrees of ws again where it was, each on the branch it had. What is still there stays as it is.
func (d *Daemon) recreateFolderWorktrees(ctx context.Context, ws protocol.Workspace) error {
	if err := os.MkdirAll(ws.Cwd, 0o755); err != nil {
		return err
	}
	for _, rel := range ws.RepositoryWorktrees {
		repo, wt := filepath.Join(ws.OriginalWorkDir, filepath.FromSlash(rel)), filepath.Join(ws.Cwd, filepath.FromSlash(rel))
		base := d.folderBaseBranch(ctx, repo, ws.BaseBranch)
		var err error
		if isDir(wt) {
			err = d.git.RestorePartialWorktree(ctx, repo, ws.Branch, base, wt)
		} else {
			_ = d.git.PruneWorktrees(ctx, repo)
			_, err = d.git.CreateWorktree(ctx, repo, ws.Branch, base, wt)
		}
		if err != nil {
			return fmt.Errorf("restore worktree of %s: %w", rel, err)
		}
	}
	if _, err := d.git.CopyBeside(ctx, ws.OriginalWorkDir, ws.Cwd, ws.RepositoryWorktrees); err != nil {
		return fmt.Errorf("restore the files beside the worktrees: %w", err)
	}
	if d.watcher != nil {
		d.watcher.Watch(ws.Cwd)
	}
	return nil
}
