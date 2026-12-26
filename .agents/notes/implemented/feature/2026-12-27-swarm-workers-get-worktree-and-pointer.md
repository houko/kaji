# Agent Note: Every swarm worker gets a worktree and a pointer

Status: implemented

## Problem

A worker had one or the other. Without `canvas` in the call it got a worktree and nobody saw it on a canvas. With `canvas` it got a pointer, but only once it drew, and all painters shared the checkout of their lead. The lead had to know the option and choose, although the user wants to see every swarm at work and wants no worker in another's files.

## Decision

- **The scheduler creates both with the worker.** Every swarm opens the canvas of its lead. When the `swarm` tool returns, each worker it started has a worktree on a branch of its own and a pointer. No option asks for it.
- **`canvas` only says that the workers paint** instead of changing code, and how large the picture is. Painters have worktrees like all others.
- **The pointer follows the work.** The daemon puts it up on any update of a session that is at work and carries `kaji.canvas`, and takes it off when the session rests. A retry, a restart and a later message need no code of their own. [Pointers follow the painter's work](../bug-fix/2026-12-26-canvas-pointers-follow-the-painters-work.md) made this rule for leaving; it now holds for coming too.
- **A worker on another host has its pointer on the lead's canvas** as long as its task is at work. The lead's daemon has no session of it, so the task decides. The pointer shows that it works and cannot draw, since host links go one way.
- **A session keeps its pointer.** When it returns it has the same ID and color, so a long conversation with a worker does not fill the board with pointers that left.
- **`kaji.painter` marks who only paints.** `kaji.canvas` no longer says so. Only painters count as a quarter of a core.
- **A missing pointer never stops work**, but a worktree that cannot be created does, as before.

## Alternatives considered

- **Give a pointer only to painters, and a worktree to them as well**: no canvas that stays empty while code is written. The lead would still have to choose for the user to see the workers.
- **Let the scheduler put up every pointer**: one place for hosts near and far. It hears nothing of a worker that gets a message after its swarm is over.
- **Refuse to paint outside of a repository**, so that no worker is ever without a worktree: one rule without exceptions. Painting in a plain folder works today and touches no files, so these painters go on in their lead's workspace.
- **Keep `kaji.canvas` for painters and give other workers a new label**: no change to what counts as a painter. Every place that follows a pointer, in the daemon and in the app, would have to know two labels.

## Consequences

- The Canvas button shows for the lead of every swarm. The picture of a swarm that changes code stays white unless a task asks for a drawing.
- Painters in a repository cost a checkout each, and the project's setup runs in it. Workspace cleanup removes these worktrees like those of other workers.
- The message about a finished painter names no branch, since its work is on the canvas.
- Workers have two more tools, `canvas_look` and `canvas_draw`.

## Verification

`swarm_pointer_test.go` in `server` starts a swarm over two daemons with nothing but tasks, and painters in repositories with and without commits. `TestPointerComesBackAsItWas` in `canvas` covers a pointer that returns and one that never draws. `TestWorkspaceCleanupFinishedSwarmWorkers` tells painters with a worktree from those in their lead's workspace.
