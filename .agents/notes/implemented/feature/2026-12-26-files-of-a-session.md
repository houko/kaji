# Agent Note: The files a session wrote can be listed

Status: implemented

## Problem

The Changes pane shows what git sees, for the whole workspace. In a folder without git there is nothing to look at, and when several sessions work in one workspace it does not say which of them wrote a file. The daemon has recorded the files of each session since search could look for them, but only answered which sessions touched a given file.

## Decision

`session.files.request` lists the files of one session from that record: those of its edit and write tool calls and those of its turns' diffs, each once, the last changed first. "Files of this session" in the session's menus and the command center shows them and opens the chosen one; `kaji session files` prints them.

- **Paths are relative to the session's folder** when they are in it, so a file recorded once by its full path and once by a diff is one row.
- **Deleted files stay in the list** and are marked, but cannot be opened. Only files in the session's folder are looked at: a device that may read the workspace must not learn what exists elsewhere on the computer.
- **At most 1000 files**, and the list says so when there are older ones.
- **The entry shows only for computers that can answer**, by a feature flag of the daemon.

## Alternatives considered

- **A pane of its own**: the list is looked at to open one file, which a palette does with the keyboard alone.
- **Watch the folder**: it would also list what other programs wrote, and nothing from before the daemon started.

## Consequences

- Files that a shell command writes appear only where a turn's diff sees them, which needs git.
- The list is read when it opens and does not follow a session that is still running.

## Verification

`TestSessionFilesNeedNoRepository` covers both sources, a file outside the folder and a deleted one. `TestKajiSessionFiles` runs a demo turn that writes documents in a folder without git and opens them from the list on a desktop and a phone.
