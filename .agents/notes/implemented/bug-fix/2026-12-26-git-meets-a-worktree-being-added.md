# Agent Note: Git gives up when it meets a worktree that is being added

Status: implemented

## Problem

Before git creates or deletes a branch or a worktree, it reads the records of all worktrees of the repository. While another git adds one, the `commondir` file of its record is empty for a moment, and git then ends with `fatal: failed to read .../commondir`. Sessions that start together add their worktrees at the same moment, so one of them could fail. In a swarm, one such failure on the only computer that could do the work also failed the tasks that were still waiting.

## Decision

- **A half-written record is a reason to wait.** `halfWrittenWorktree` recognizes the message, and `runGit` repeats the command as it does for a taken `index.lock`: up to six times within about 1.5 seconds.
- **`git worktree add` cleans up before it is repeated**, because git may have created the branch or the folder by then. A branch that the caller made before the command stays until the last attempt has failed.

## Alternatives considered

- **One lock for each repository**: no retry. The lock would be held during the whole checkout, which takes minutes in a large repository, and it does not stop a git that the user or an agent runs.
- **Repeat the task in the swarm**: a session or a card that starts by itself would still fail.

## Consequences

- A record that stays broken, for example after a full disk, makes creating a worktree fail a few seconds later than before, with git's own message. Newer versions of git have created the branch by then, and it stays, because no git can delete it until the record is repaired. The error says that something was left.
- The message is recognized by its text, like the other failures of git.

## Verification

`TestWorktreeAddWaitsForAnotherOneBeingWritten` empties the file and fills it again after 250 ms. It covers a new branch, a branch made earlier, the deletion of a branch and a record that stays broken.
