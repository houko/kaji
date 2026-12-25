# Agent Note: A conversation says when its session works in another worktree

Status: implemented

## Problem

A session is asked to do its work in a worktree of its own, or decides to. From then on its workspace shows files, changes and a terminal of a folder where nothing happens. The user has to notice that, find the path in the transcript and open it by hand.

## Decision

- **The daemon says where a session works** (`SessionSnapshot.WorkFolder`), from finished calls that wrote a file or changed a checkout with git. The folder must be a worktree of the repository the session belongs to, as `git worktree list` has it. Reading, going into a folder, and adding a worktree do not count, since a session does these in passing or for others.
- **It goes back to empty** as the session changes files in its own folder again, or once the worktree is gone.
- **The app offers and never switches.** A notice over the conversation leads to the workspace of that worktree, or adds one for it without creating anything on disk. Closing the notice holds until the session works somewhere else.
- **The session stays in its own workspace.** Its checkpoints, rewind and changed files still belong to that folder, so the notice speaks only of where it works.

## Alternatives considered

- **Move the session to the other folder**: the panes would follow by themselves. The agent's process keeps its working directory, and checkpoints and rewind would point at a folder they were not taken in.
- **Let the panes follow without a word**: the files change under the user while they read them.
- **Any folder outside the workspace**: a session also writes to temporary folders and to other repositories, and most of these are not worth a workspace.

## Consequences

- A script that writes files without git or an edit tool is not noticed.
- Older daemons do not say it, and the app then shows nothing.
- A closed notice comes back after a restart of the app.

## Verification

`work_folder_test.go` in `packages/daemon/session` covers which calls count, the way back and a removed worktree. `session_folder_test.go` in `internal/state` covers when the notice shows. `TestKajiSessionFolder` runs it in the app against a daemon.
