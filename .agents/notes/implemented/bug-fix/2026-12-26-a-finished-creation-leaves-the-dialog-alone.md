# Agent Note: A finished creation leaves the reopened dialog alone

Status: implemented

## Problem

Making the worktree of a large repository can take minutes. New Workspace can be closed and opened again for the next task meanwhile. When the first creation ended it closed the dialog, emptied it and went to the new workspace, and the text of the next task was lost.

## Decision

- **Dialog open again**: it stays as it is, and a notice with an Open button leads to the finished workspace.
- **Dialog closed**: the app goes to the new workspace, as before.
- **The form** is emptied only when it still holds exactly what was submitted.

## Alternatives considered

- **A form for each creation**: the second one could be submitted while the first still runs. It means several creations at a time in the state and in the interface, for a wait that is rare.

## Consequences

- Create in the reopened dialog stays busy until the first creation has ended.

## Verification

The tests hold back a real `git worktree add` and run on the desktop and the phone, with and without a terminal.
