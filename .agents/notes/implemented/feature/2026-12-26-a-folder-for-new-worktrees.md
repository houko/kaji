# Agent Note: A folder for new worktrees

Status: implemented

## Problem

Kaji put every worktree beside its repository. The folder of a user's projects filled up with `<repository>-wt-<branch>` folders, and worktrees could not live on another disk when the system disk was short of space. Four places in the git and server packages built the same path.

## Decision

`worktrees.root` in the daemon's config names the folder. Settings > Worktrees & cleanup edits it for the host that is shown, and `kaji daemon config set worktrees.root` does so on the host itself. It is empty by default, and then nothing changes.

- **One function decides the place.** `git.Service.WorktreeDir` replaces the four copies, so branches, pull requests, slugs and the path that a plugin's `worktree.create.before` hook gets all follow the setting. A caller that names a folder still gets that one.
- **The name keeps its form, `<repository>-wt-<branch>`.** Repositories of the same name share the folder, so a name that is taken there gets a number.
- **The daemon tries the folder when it is set through the app.** It makes the folder and writes to it once, and refuses one that is on a missing or read-only disk with the reason. A relative path is refused too, as it would depend on where the daemon was started.
- **The disk of the folder counts for automatic placement and for the warning about little space**, also before the first worktree is there.
- **A client that predates the setting must not change it**: the config request keeps the current value when the field is missing. The app shows the row only for a daemon that knows the setting.

## Alternatives considered

- **Go back to the place beside the repository when the folder cannot be used**: a session would start, but it would fill the disk the user wanted to spare, and nobody would notice.
- **A folder per repository below the root**: it needs the same number for repositories of one name and makes paths longer.
- **A setting per project**: the reason for the folder, a full disk, is one of the computer. A caller can name a folder for a single worktree.

## Consequences

- Worktrees that exist stay where they are.
- A folder set with `kaji daemon config set` or in the file is only checked for its form. A worktree that cannot go there then fails with the reason.
- On Linux a disk that is not mounted leaves its mount point as an ordinary folder, which looks usable.

## Verification

`TestWorktreeRoot` covers the place of a new branch, a checked out branch, a named folder and a taken name. `TestWorktreesGoToTheChosenFolder` sets the folder through the daemon, has two unusable ones refused, and creates a worktree and a workspace. `TestConfigFromAnOlderClientKeepsTheCaps` covers the older client, and `TestKajiAcceptSettings` the row in the app.
