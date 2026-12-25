# Agent Note: A git read that failed is not a status

Status: implemented

## Problem

When git ran out of time, the daemon sent and stored what it had read so far. A folder with changes then looked clean, an archive did not ask about them, and the automatic cleanup could delete the worktree. A branch lost its pull request whenever the forge did not answer.

Callers that asked for the same folder shared one read through `singleflight`. That read had no time limit and nobody could stop it, so a git that hung kept every later caller of the folder waiting too.

## Decision

- **A failed read is no news.** It returns an error, is neither sent nor stored, and the last good status stays. A checkout whose changes cannot be read counts as changed wherever a wrong "clean" would delete work.
- **A branch keeps its pull request** until the forge says that there is none, or the branch changes. It is held in memory.
- **Shared reads end with their last caller.** `sharedReads` (`packages/daemon/git/shared_read.go`) counts who waits, stops the read when nobody does, and lets the next caller start a new one. Reads in `packages/daemon/git` that callers share must go through it.

## Alternatives considered

- **`singleflight` with a time limit inside the read**: no code of our own. The limits of the callers differ from seconds to minutes, so one limit is either too short for a large repository or keeps the others waiting behind a git that hangs.
- **No sharing**: every caller stops its own git. A folder that several workspaces and windows show would be read by as many processes at once, which is what makes git run out of time.
- **Send the failed read with a mark**: the app could show that the status is old. Every client and every place that asks whether a folder is clean would have to know the mark, and older ones would go on to believe it.

## Consequences

- Where `git status` always fails, as with a damaged index, the folder keeps its last status and nothing says that it is old.
- After a restart of the daemon, a branch shows no pull request until the forge answers.

## Verification

`shared_read_test.go` covers a read that is shared, one that is left by its only caller, and one that is asked for again. `TestUnfinishedStatusIsNotReported` lets git hang under the daemon.
