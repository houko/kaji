# Agent Note: Start a task without its worktree

Status: implemented

## Problem

A task given out from the new task page gets a worktree of its own. When git cannot make it (a failing hook, a full disk, a broken base branch), the task stayed in the list with Try again and Restore only. To work in the project's folder instead, one had to restore the text, turn the worktree off and send again.

## Decision

Such a task has one more button, "Start without a worktree". It starts the same task, with its text, attachments, agent and rules, in the folder of the project.

- **Only after a failure the daemon confirmed**: `HomeDispatch.Failed` is set from the creation's own snapshot, in the workspace stage and with a known outcome. An answer that was lost may stand for a task that runs, and a second start would then give the work out twice. Such a task keeps Try again, which replays its key.
- **A press each time**: the task never moves to the project's folder by itself. A worktree is what keeps the agent away from uncommitted work.
- **A new key**: the receipt of the failed creation stands for the worktree, so the start in place is a creation of its own. The record changes before the request is sent, so a lost answer is retried under the new key.
- **On the active host**: a task for which the daemon was to choose the host needs a worktree to travel, so without one it stays.

## Alternatives considered

- **Falling back by itself**: the agent would write into a checkout that the user asked it to stay out of.
- **A switch in the settings of the project**: it decides before one has seen the error.

## Consequences

- Several agents at once (an arena) keep their own worktrees and do not offer it.
- A failure while the session starts does not offer it, as the worktree then exists.

## Verification

`TestDispatchInPlaceOnlyAfterACertainFailure` covers when it is offered, `TestKajiStartWithoutWorktree` starts a task after a failing post-checkout hook and finds one workspace and one session in the project's folder.
