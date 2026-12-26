# Agent Note: A merge removes the worktree

Status: implemented

## Problem

Worktrees stayed after their pull request was merged, until somebody deleted them by hand. A rule for it existed and was off. With it on, a merge was only noticed for a pull request the daemon had seen open before, the branch stayed, a worktree with unsaved work was mentioned in the log only, and nothing looked again before the daily cleanup. The pull request of an archived workspace was not read any more, so its worktree looked unmerged for ever.

## Decision

The merged rule (`auto_archive_on_merge`) is on by default. `server/merged_cleanup.go` handles a merge, and all ways to it end in `cleanUpWorkspaces`, so the protections are those of every cleanup.

- **Three ways to notice a merge**: the event `pr.merged` of the repository watch or of a session's own pull request, the poller of the workspaces, and the sweep of garbage collection. The sweep reads the pull requests of archived workspaces, which nothing else does.
- **The repository watch runs for this alone**, when no webhook or control center wants its events, and then reports merges only. It costs one REST request per repository every 30 seconds, which is free while nothing changed. The poller asks with GraphQL, whose quota all tools of the user share. On the host this was made for it was used up again and again, and a merge would have gone unseen until it was back.
- **The commit is the proof.** What is in the head of the merged pull request, or in the base branch after a fetch, is merged. This covers a squash merge whose branch the forge deleted, which leaves the commits on no remote. The local branch is then deleted by force, as `git branch -d` does not know of the merge.
- **Commits from after the merge keep the worktree** (`unmerged`), also when they are pushed. Somebody goes on working on that branch.
- **What stays is reported once for each cause**, as the event `worktree.cleanup` and in the daemon status, and looked at again every 10 minutes. Causes that pass by themselves, such as a running session, are in the status only.
- **Existing configs are switched over once** (`merged_cleanup_version`). Each of them has the old default written out, so nobody can tell it from a choice. Switching the rule off afterwards lasts.
- **A workspace that the user brings back stays**, as `AutoArchivedPRURL` names the pull request it went for.

## Alternatives considered

- **A setting of its own in `gc`**: it would have reached existing installations without touching their settings. The switch in the app would then say off while worktrees go.
- **Change only the default**: nothing is overridden. No existing installation would get it, including those that ran out of disk space.
- **Trust the state of the pull request alone**: simpler. A branch name that is used again finds the old pull request, and new work would go with it.
- **Remove the worktree under a session that is done but was used just now, and wait for no one**: this is what happens at the moment of the merge, when the session has nothing left to do. When something was at work then, an hour of quiet is waited for, as [a merge waits for the session at work](../bug-fix/2026-12-26-a-merge-waits-for-the-session-at-work.md) explains.
- **Keep reading every worktree's pull request each minute**: the watcher did so while the rule was on. The poller reads the same every 20 seconds while a pull request is open, so by default it would only have used up the quota.

## Consequences

- Somebody who had switched the rule off on purpose has to do it once more.
- Ignored files that exist only in the worktree keep it, as in every cleanup.
- Without an answer from the forge nothing is removed, unless the event carries the commit that is checked out.
- A host notices its merges itself, also when a control center watches the same repositories, and needs a GitHub sign-in for it.
- The sweep reads archived workspaces with GraphQL, so it can miss one while the quota is used up and finds it at the next run.

## Verification

`TestMergeRemovesTheWorktree`, `TestMergeKeepsWorkAndSaysWhy` and `TestGarbageCollectionSweepsMergedWorktrees` squash-merge into a real remote that deletes the branch, with a stand-in for `gh`. `TestMergeIsSeenWithoutTheQuotaOfGh` has a `gh` without quota. `TestMergedCleanupIsSwitchedOnOnce` covers the config.
