# Agent Note: Workspaces at work are ordered by when their work began

Status: implemented

## Problem

The rows of workspaces at work were ordered by their last change. A rename, a finished subagent or a status report moved a row to the top, so the list did not hold still while two sessions ran, and a click could land on another row.

## Decision

They are ordered by when the work began, the latest on top. That is the start of the turn that has run longest, or the time the session was made when its turn has no start.

- **Memory**: the start is remembered while the workspace stays at work, also when its main turn ends and its subagents go on.
- **Always followed**: the memory is kept up to date even while no list shows it. Otherwise work that ended and began again unseen would keep the old place.
- **Equal times** are ordered by ID.

## Alternatives considered

- **Order by name or by when the workspace was made**: such a list never moves. It does not show what was started last, which is what one usually looks for.

## Consequences

- The start is held in memory. After a restart or a switch of the active host it is taken from the turns that run then.
- A queued message or the next turn of a goal counts as new work, because the session is idle in between.

## Verification

The tests of the sidebar's order in `apps/kaji/internal/state`, and a scenario that compares the rows by their place in the window.
