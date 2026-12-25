# Agent Note: Slow daemon operations write only the fields they own

Status: implemented

## Problem

Setting a base branch, adopting an arena winner and restoring a worktree read a workspace, run Git for seconds, and saved the whole record they had read. A name, a label or an archive changed meanwhile was overwritten. Approving a setup command did the same to a project, and `project.update` replaced the whole project with the copy a client had, which can be older than what the daemon recorded.

## Decision

A change that follows a slow step goes through `Store.UpdateWorkspace` or `Store.UpdateProject`, which read the latest record and save it under one lock. The change function sets only the fields of its operation and must not call the store.

- **Restore**: `unarchiveWorkspaceRecord` writes only when `Archived` still is what it was when the operation began. A workspace archived or restored meanwhile stays as it is.
- **`project.update`**: the client still sends the whole project. The daemon keeps its own `Path`, `IsGitRepo`, `RemoteURL`, `AllowedSetupHashes` and `CreatedAt`, since no client edits them, and refuses a project that no longer exists.
- **Arena**: an adoption whose merge succeeded and whose status could not be saved returns an error that names both. The merge stays.

## Alternatives considered

- **Hold the store lock during the Git command**: nothing could change meanwhile. Every other write of the daemon would wait for Git, which can take minutes in a large repository.
- **Send only the changed fields of a project**: it would close the same gap between two clients. It needs a new message, while the fields that were lost in practice are the ones the daemon owns.

## Consequences

- Edits of different fields made at the same time all last, and a removed workspace or project does not come back.
- Two clients that edit the same project at once still overwrite each other's name and settings, as before.
- A new field of `Project` that only the daemon sets has to be added to the list in `project.update`.

## Verification

`workspace_edits_test.go` in `packages/daemon/server` holds Git at the slow step, changes the record meanwhile and checks what is left. Its tests fail when the whole record is saved.
