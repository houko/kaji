# Agent Note: A merge waits for the session at work

Status: implemented

## Problem

With the cleanup rule for merged pull requests on, a merge seen on the forge archived the workspace at once. It stopped a session in the middle of its turn, killed the terminals and removed the worktree. A session that merges its own pull request was the usual victim: it never got to report. The daily cleanup of the same rule keeps such a workspace, as well as one the user pinned, one with a running setup, and one whose worktree holds another repository. The archive at merge time had its own, shorter list of checks.

## Decision

`autoArchiveIfSafe` asks `evaluateWorkspace`, the decision that the preview, the daily run and a cleanup by hand share. It keeps its own checks that the merged head is the local one and that the tree is clean and in sync. The only difference is `cleanupMode.merged`, which leaves out the hour of grace after the last activity: at merge time something almost always just happened, and the rule would never act.

A workspace that is kept is logged with the reason and nothing else happens. No error is shown, and the workspace does not count as archived for this pull request. The daily run takes it once nothing works there and an hour has passed.

## Alternatives considered

- **Copy the missing checks**: the two lists had already drifted apart once.
- **Archive as soon as the session finishes**: the user may be about to read its answer or write to it again, and one more trigger would need its own rules for that. The daily run already waits an hour.

## Consequences

- A workspace can stay up to a day longer than before when something worked in it at the moment of the merge.
- A terminal in which a development server runs keeps the workspace, as in the daily run.
- Two workspaces that share one worktree both stay, as in the daily run. Before, the merge archived both.

## Verification

`TestMergeLeavesAWorkingSessionAlone` merges the pull requests of three workspaces: one with a session in its turn, one that is pinned and an idle one. Only the idle one is archived, the session goes on, and the daily rules take its workspace later. On the code before, the session was stopped and its worktree removed.
