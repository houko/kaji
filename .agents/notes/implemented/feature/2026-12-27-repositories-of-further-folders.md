# Agent Note: Git views reach the repositories of further folders

Status: implemented

## Problem

A workspace can span further folders, but the header, Changes and Git showed only the repository the workspace is in. Work that a session did in a shared library could not be reviewed or committed there.

## Decision

- The list of repositories that a plain folder already has now also holds those of its further folders: the folder itself when it is inside a repository, or the ones below it. They go by the folder's name on screen and by their full path everywhere else.
- A workspace that is a repository itself shows it first, as before. While a further folder has another one, the header has the switcher that plain folders have, with the workspace's own repository at the top.
- A further folder may be a part of a repository. It is then shown as a workspace on such a folder is.
- Review comments keep the full path of their file and show with the repository they are about.
- Taking a folder out of the workspace while its repository is chosen goes back to the workspace's own.

## Alternatives considered

- One list of changes across all repositories: each has its own branch, base and pull request, so a commit or a push would have to ask which one is meant.

## Consequences

- The daemon answers with the repositories of further folders in a field of their own, `further`. An older app does not know it and keeps to the workspace's own.
- What works on a whole workspace, such as a review session or archiving after a merge, still needs a workspace of its own for such a repository, as for the ones below a plain folder.
- A phone shows them for a plain folder. For a workspace that is a repository it has no switcher.

## Verification

- `TestRepositoriesOf` in `packages/daemon/git`, `TestRepositoryOfAFurtherFolder` in `apps/kaji/internal/state`.
- `TestKajiFurtherRepositories`, `TestKajiFolderRepositories` and `TestKajiSwitchRepository`.
