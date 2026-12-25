# Agent Note: Cleanup deletes a branch whose work landed by squash or rebase

Status: implemented

## Problem

A squash or rebase merge leaves the branch's own commits out of the base branch, so `git branch -d` refuses every branch merged that way. Workspace cleanup kept each of them for a review by hand. Without a recorded pull request it also counted their commits as unpushed and kept the whole worktree.

## Decision

`git.Service.LandedIn` proves that a commit's work is in the base branch: merging it with `git merge-tree --write-tree` gives exactly the base's tree. The base counts with its local branch and with origin's copy. Cleanup uses the proof twice, to stop counting landed commits as unpushed and, in `DeleteLandedBranch`, to force-delete a branch that git refused.

- **False means "not proven"**: a conflict, a git before 2.38 and a missing base all keep the branch as before.
- **No work of its own proves nothing**: a branch whose commits cancel out also merges to nothing, but none of it reached the base, so it stays.
- **Only what is on disk**: cleanup does not fetch for this. A merge on the forge counts once the base was fetched.

## Alternatives considered

- **Trust the merged state of the pull request**: it needs the forge, and it says nothing about commits made after the merge. Cleanup still uses it for the unpushed count, and only while the pull request's head is `HEAD`.
- **Compare changed lines with the base's history**: alma does this for its sidebar marks, and it also recognises work that the base reworded later. It tolerates a few missing lines, which is fine for a mark and not for a deletion.
- **`git cherry`**: it matches patches one by one, so it finds a rebase merge but not a squash of several commits.

## Consequences

- A branch whose lines the base changed again after the merge conflicts or differs, so it is still kept for review.
- Steps between the first and last commit of a squash-merged branch exist only in the reflog once the branch is deleted, as after any squash merge.

## Verification

`TestLandedIn` covers squash and rebase merges, later work on either side, a partial pick, a revert and commits that cancel out. `TestWorkspaceCleanupSquashMerged` runs a cleanup over a squash-merged and an unmerged worktree.
