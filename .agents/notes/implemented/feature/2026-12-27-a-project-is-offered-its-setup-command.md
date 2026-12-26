# Agent Note: A project is offered its setup command

Status: implemented

## Problem

A new worktree has none of the dependencies of the main checkout. Kaji runs a setup command there, but only once somebody typed it into the project's settings, and an empty field does not say which command would do.

## Decision

- **The host names the command, the user takes it.** `project.setup.suggest.request` answers with the install command of the lockfiles and manifests in the project's folder, several ecosystems joined. The project's settings show it under the empty field and a press fills it in; saving stays the user's. `kaji project suggest-setup` prints it and saves it with `--use`.
- **Nothing runs unasked.** An install command executes scripts of the repository and of its dependencies.
- **The lockfile is kept to** where the package manager has a switch for it, so that a new worktree does not start with a changed file.
- **Shared folders count.** A project that links `node_modules` or `.venv` into new worktrees is not told to install into them, which would write into the main checkout.
- **Setup commands of the repository win.** They run instead of the project's, so there is nothing to suggest beside them.
- **Python packages go into the project's own environment**, never into the Python of the system.

## Alternatives considered

- **Installing by itself after making a worktree**: other apps do this. It goes around the approval Kaji asks for before a repository's commands run, and a failure would be seen by nobody.
- **Looking into subfolders**: a repository with several packages usually installs from its top, and a guess for each folder would be long and often wrong.

## Consequences

- Apps show nothing new with a host that cannot answer.
- A package manager that is not on the list, or one used only in a subfolder, gets no suggestion, and the field works as before.

## Verification

`TestSuggestSetup` and `TestPythonInstallKeepsToTheProject` cover the choice of the command, `TestCLIProjectSettings` the request and the command line, and `TestKajiWorktreeSharedDirsAtRiskVisual` the field in the app.
