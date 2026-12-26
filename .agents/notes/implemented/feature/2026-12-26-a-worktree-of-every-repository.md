# Agent Note: A worktree of every repository in a folder

Status: implemented

## Problem

A workspace on a folder that holds a backend and a frontend as separate clones can work with each of them, but only in the folder itself. Asking for a worktree was refused, because the folder is no repository, so two sessions on such a project always shared their files.

## Decision

- **The same switch, no new one.** A request for a worktree of a folder that is no repository makes a folder with a worktree of each repository in it, at the same places, all on one branch. It works from the app, the command line, schedules and the tools of sessions alike.
- **The workspace stays one on a plain folder** (`directory`) and gets `repositoryWorktrees`, the paths of its worktrees. Everything that works on one checkout keeps leaving it alone, and the list of repositories and the switch between them work in it as they do in the folder. `Workspace.OwnsWorktree` is what archiving asks.
- **All or nothing.** When one worktree cannot be made, the others and the branches made for them are removed again and the error names the repository.
- **What lies beside the repositories is copied**: instructions for agents, a compose file, a Makefile, up to 2 MB a file, 12 MB and 500 files. Dependencies, build output and folders with a repository in them are not. What is left out for its size is in the daemon's log.
- **Archiving asks about all of it.** Changes that are not committed in any repository, ignored files that the original lacks, and files beside the repositories that differ from the original are named before anything is deleted, and without force nothing goes while one of them is there. The branches stay, and undo brings the folder back. The folder stays when another workspace uses it or a repository in it, which is asked again right before the deletion, with force too. The same holds for an ordinary worktree, whose teardown leaves time to open it again: it was asked only before the teardown, so such a worktree was deleted under the workspace that had just opened it. When the list of workspaces cannot be read, nobody counted as using the directory; now it stays, and the archived workspace says why.
- **At most 12 repositories.** A folder with more is where somebody keeps projects.

## Alternatives considered

- **A kind of its own for the workspace**: every client and every place that tells kinds apart would have to learn it, and older apps would show a kind they do not know.
- **One workspace for each repository, grouped**: a session works in one folder, and a change across two repositories is one piece of work.
- **Links to the files beside the repositories instead of copies**: a session that edits them would edit the original.
- **A checksum of each copy, to tell who changed it**: comparing with the original needs no record. Changing the original later only leads to a question.

## Consequences

- `worktree.setup` and `worktree.teardown` of the repositories do not run, nor do worktree plugins that manage worktrees themselves. Files named in `.worktreeinclude` and shared directories are taken over for each repository.
- The generated branch name stays; only that of a single worktree follows the title.
- A pull request, an existing remote branch by its reference and an arena are about one repository and are still refused for a folder.
- Workspace cleanup does not suggest these workspaces.

## Verification

`TestWorktreeOfEveryRepositoryInAFolder` covers making, refusing, archiving and restoring with real repositories, `TestFolderRemovalLeavesAFolderOpenedMeanwhile` a repository opened between the archive and the deletion, `TestWorktreeOpenedDuringTheTeardownStays` an ordinary worktree opened during its teardown, `TestWorktreeStaysWhileTheWorkspacesCannotBeListed` a list that cannot be read, `TestFolderWorktreesAreMadeTogether` a failure in one of them, `TestFolderWorktreeSources` and `TestCopyBeside` what is taken over, and `TestKajiFolderWorktrees` the dialog and the archive in the app.
