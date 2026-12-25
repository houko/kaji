# Agent Note: Repositories inside a worktree keep it

Status: implemented

## Problem

A worktree can hold another repository in one of its folders, for example a library that an agent cloned next to the code. When that folder is ignored, `git worktree remove` deletes it without a word, and `git status` of the worktree says nothing about it. The checks before a removal missed it too:

- Workspace cleanup deleted the worktree when its rules let local files go ("Unpushed commits" or "Uncommitted changes" under "Keep when").
- With the default rules it deleted the worktree when the repository lay in a folder with the name of build output, such as `vendor` or `node_modules`, because the check of local files skips those names.
- Archiving a workspace and `kaji worktree remove` skipped those names in the same way or did not look at all.

Changes and commits that were only in that repository were gone, and no branch of the main repository held them.

## Decision

- **`git.NestedRepositories` looks for them.** It starts from the untracked folders that git lists without any ignore rules and goes through them, whatever their names are. It follows no links, because a removal only unlinks them.
- **What counts as unsaved**: a changed or new file, a stash, or a commit that no remote branch has. A repository without a remote has all of its commits only there. The commits of a linked worktree whose repository lies elsewhere stay with that repository, so only its changes and the commits of a detached HEAD count.
- **Not knowing counts like unsaved work.** The search ends after 250,000 folders. When it ends early, a folder cannot be read or git cannot read a repository, the worktree stays and the reason is named.
- **One check for every way to remove a worktree.** `git.RemoveWorktree` refuses without force, and so does a removal that a plugin carries out. Cleanup reports the new cause `nested_repository` at every "Keep when" level. The list of files at risk names the repositories, so the dialog of an archive shows them.
- **Force still removes it**, after a dialog that names what is lost, as for uncommitted changes.
- A repository that is clean and pushed goes with the worktree as before.

## Alternatives considered

- **Take the build folder names off the list of the file check**: every worktree with a `node_modules` would then hold thousands of files at risk.
- **Look only at the first levels of a folder**: fast, but package managers put sources at `vendor/<host>/<owner>/<name>`, and a missed repository is lost work.
- **Keep every worktree with a repository inside**: cleanup would never remove the worktrees of projects whose dependencies are clones.

## Consequences

- Looking through a large `node_modules` takes some hundred milliseconds. Cleanup does it only for a worktree that a rule would delete.
- Bare repositories are not looked for, and a commit that only a local tag holds does not count.
- Older apps show no reason for the new cause next to a kept workspace.

## Verification

`TestCleanupKeepsWorkOfRepositoriesInAWorktree` runs the cleanup of a daemon and lost the repository in all five cases with work before the change. `TestNestedRepositories` covers each kind of work, links, damaged repositories, linked worktrees and the forced removal. `TestNestedRepositoriesUnfinishedSearch` covers the limit and a folder that cannot be read. `TestKajiWorkspaceCleanupVisual` shows the reason in the cleanup list.
