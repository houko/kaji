# Agent Note: The daemon copies its database daily, and a copy can be restored

Status: implemented

## Problem

The database holds every project, session and conversation, and Kaji copied it only before the first start of another version. A damaged database or a deleted project between two upgrades could not be recovered, and the copies that existed had to be put back by hand, including the right treatment of SQLite's log file. A conversation could only be exported from the app, one at a time through the clipboard.

## Decision

`store.CopyDaily` makes one copy a day in the home's `backups` folder with `VACUUM INTO`, on a read-only connection of its own. The daemon asks for it every hour, so a computer that sleeps or restarts often still gets its copy. `kaji daemon backup list`, `create` and `restore` manage the copies, and `kaji session export` prints a whole conversation as Markdown or JSON.

- **Each kind has its own retention**: the last three daily copies and the last two made before an upgrade or a restore. Frequent upgrades cannot push out the daily ones, and copies made by hand are never deleted.
- **No copy without a change**: an unused database keeps its older copies instead of three equal ones. The modification times of the database and its log tell.
- **The disk comes first**: a copy that would leave less than 2 GB free is skipped and logged.
- **Restore needs the instance lock**: the daemon has to be stopped, and none can start meanwhile. The copy is checked before anything is touched, and the replaced database becomes a copy itself, so a restore can be undone. When the database is too damaged to copy, its files are kept as they are.

## Alternatives considered

- **Restore inside the running daemon**: every subsystem holds state from the database, so it would have to restart anyway.
- **SQLite's online backup API**: it also copies while others write, but starts over when they do, and it keeps the free pages that `VACUUM INTO` drops.
- **Export through the daemon to a file**: the client already reads the whole timeline, and a shell redirection writes the file with the permissions the user expects.

## Consequences

- The backups folder holds up to five automatic copies, each about as large as the database.
- Restoring an old copy also restores what belongs to the same database, such as pairings and stored tokens. A device that was removed after the copy was made is let in again, which the help of `restore` says. Settings in `config.yaml` and project files are untouched.

## Verification

`TestDailyCopies` and `TestRestore` cover the retention of each kind, an unchanged database, a full disk, undoing a restore and damaged files. `TestCLIDaemonBackup` runs the commands against a running and a stopped daemon, and `TestCLISessionExport` exports a conversation in both formats.
