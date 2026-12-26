# Agent Note: One active repository in a plain folder

Status: implemented

## Problem

A workspace on a plain folder listed the git repositories below it, but every git action still worked on the folder. To look at a diff, commit or push, each repository needed a workspace of its own, although one session changes several of them.

## Decision

A workspace on a plain folder has at most one active repository. `AppState.GitWorkspace()` is the workspace that git works in: the selected one, or a copy of it whose `Cwd` is the chosen repository and which has no project, branch or base branch of its own. Every git request of the app takes its folder from there.

- **One place to switch**: `ChooseRepository` changes the choice and clears what was read of the repository before. The rows of the list, the menu in the header and the phone call nothing else. `TestGitRequestsUseGitWorkspace` parses the client, the state and the UI, and fails for a function that sends a git request and uses `SelectedWorkspace`.
- **A checkout has an ID**: `CheckoutID()` is the workspace ID, with the repository's path after it when one is chosen. Runs, failures, drafts and forms are kept by it, so an ordinary workspace has the keys it had.
- **An action keeps its repository**: a dialog takes the workspace when it opens and runs with `Ship.RunIn`. Switching closes dialogs and forms and builds the panes anew, and an answer about the repository before is dropped.
- **Files stay with the folder**: Files, terminals, sessions and review notes know a file by its path below the workspace. `WorkspacePath` turns a path of a diff into that one, and `CheckoutPath` is the path that git gets.
- **A repository that is gone gives way to the list**, with a message. A status for a plain folder inside a repository further up counts as gone too, so git never works on that one.
- **The choice is stored relative to the workspace**, in the app and not in the daemon, because two devices may look at different repositories.
- **`hasOrigin` in `CheckoutStatus`**: an ordinary workspace knows from its project whether there is a remote. A chosen repository has no project.

## Left off for a chosen repository

Ship, Restack, another base branch, archiving after a merge, the repository view and a review by a session work on a whole workspace or its worktree. They are off, the Git pane says so, and "Open as a workspace" makes the repository one.

## Alternatives considered

- **The repository as an argument of every function**: about 60 callers would each have to pass it on, and one that forgot would keep to the folder without an error.
- **Change `Cwd` of the selected workspace**: files, terminals and new sessions would move with it, and a workspace update from the daemon would undo it.
- **One workspace per repository, made in the background**: they would show in the sidebar of every device, and a session's work would be spread over them.

## Consequences

- The app watches the chosen repository like any checkout. The others are read with the list only.
- Turns of a session in a plain folder have no checkpoints, so the diff of one turn stays empty for a chosen repository too.

## Verification

`TestChooseRepository`, `TestLateAnswersOfTheOtherRepository`, `TestWorkStaysInItsRepository`, `TestRepositoryGone`, `TestReviewNotesOfARepository` and `TestOrdinaryWorkspaceHasNoActiveRepository` cover the state. `TestKajiSwitchRepository` covers the desktop and the phone with real repositories.
