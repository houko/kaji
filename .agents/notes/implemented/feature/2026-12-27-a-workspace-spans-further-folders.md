# Agent Note: A workspace spans further folders

Status: implemented

## Problem

Work often needs a second folder beside the project: a shared library, the design system, the documentation. A session could reach it only with full access or by asking for every file, and the file tree, the searches and the links in replies ended at the workspace's own folder.

## Decision

- A workspace has a list of further folders, up to 16, as full paths on the daemon's computer. They are added in the file tree or with `kaji workspace folder add`, and taken out there or with `rm`, which touches no file.
- A folder must exist when it is added and be neither the workspace's folder nor in it or around it, also when links lead there. One that is gone later stays in the list and hinders no other change.
- The files service names what is in such a folder by its full path and otherwise treats it as the workspace's own: list, read, save, create, move, delete, copy in, watch, search by name and by text. Paths outside of all these folders are refused as before.
- Sessions get the folders in the way their provider takes them: Claude Code with `--add-dir`, Codex as writable roots of its sandbox, ACP agents with `additionalDirectories` when they say that they support it. Every provider is also told in the instructions of the session. A change takes effect with the next turn.
- The auto review treats the folders as part of the workspace, since the user put them there.
- The tree shows them last, with an icon of their own. Such a row can be opened, filled and taken out, not renamed, moved or deleted.

## Alternatives considered

- Links to the folders within the workspace: they would show up in Git and in builds, and tools resolve them in different ways.
- Paths such as `@library/file` for what is in a further folder: every agent, editor and terminal understands a full path already.

## Consequences

- An older app shows the folders as folders of the workspace and can work with their files; it cannot add or remove them. An older daemon does not offer them.
- Git views reach the repositories of these folders as described in "Git views reach the repositories of further folders".

## Verification

- `TestExtraDirs`, `TestWorkspaceFolders` and `TestExtraDirsOfAProvider` in `packages/daemon`.
- `TestKajiExplorerFolders`.
