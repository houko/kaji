# Agent Note: A plain folder lists the repositories below it

Status: implemented

## Problem

A workspace on a folder whose parts are separate clones had no git at all. The header showed no branch, and Changes said "<folder> is not a git repository", although every part of the work was in one.

## Decision

The daemon answers `checkout.folder_repositories.request` with the repositories below a folder that is not inside a repository itself: the path below the folder and `CheckoutStatus` as git alone knows it. The app asks only after the status said that the folder is no repository, so an ordinary workspace is read with the same requests as before. The header shows how many there are, and Changes and Git show the list. `kaji checkout repositories` prints it.

- **Bounded search**: three folders deep, at most 50 repositories and 4000 folders, level by level, so a limit cuts off what lies deepest and `incomplete` says so. It follows no links and leaves out hidden folders and folders of dependencies and build output.
- **Not into a repository**: a clone inside another one belongs to that one's list of files.
- **`changedFiles` in `CheckoutStatus`**: a file that is staged and changed again counts in both `stagedCount` and `modifiedCount`, so their sum is not the number of files.
- **An older daemon refuses the request**: the app then keeps what it showed before.

## Alternatives considered

- **Share the search of workspace cleanup (`NestedRepositories`)**: it starts from `git ls-files` of a worktree, must also look into dependencies, and reports every folder it could not read, because it guards a deletion. A list can pass over all of that.
- **Watch every listed repository**: the watcher rereads a root every 30 seconds with its pull request, which would be up to 50 calls to the forge each time. The list is read when the workspace opens, after each turn and on Refresh; a status pushed for one of the repositories for another reason updates its row.
- **A field on `Workspace`**: every client would get the list of every workspace, and the daemon would have to keep it current.

## Consequences

- The list only shows. Diffs, commits and shipping still need a workspace on the repository itself.
- An untracked folder counts as one changed file, as in `git status`.

## Verification

`TestFolderRepositories` and its siblings cover the depth, links, skipped folders, worktrees, limits and counts. `TestFolderRepositoriesShow`, `TestOrdinaryWorkspaceAsksForNoRepositories` and `TestOlderDaemonLeavesTheFolderAsItWas` cover the app, `TestKajiFolderRepositories` the desktop and the phone.
