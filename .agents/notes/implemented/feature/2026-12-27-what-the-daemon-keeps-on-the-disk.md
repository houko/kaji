# Agent Note: What the daemon keeps on the disk

Status: implemented

## Problem

The daemon's home grows with conversations, copies of the database, installed versions and cloned projects. Nothing showed how large it was or what took the room, and deleting sessions did not make the database smaller: SQLite keeps the freed pages.

## Decision

- `daemon.storage.usage` measures the home by what it holds, not by file names: conversations and the search index inside the database (`dbstat`), the rest of the database, its copies, daemon versions, cloned projects, bots, local models, logs and everything else. It opens none of the files, so the locks of the live database stay as they are.
- `daemon.storage.tidy` gives back the pages that hold nothing, with `VACUUM` and a truncated log. Whatever writes to the database waits meanwhile. It is refused while the disk has less free than twice the database and 512 MB, and a client that disconnects does not stop it.
- The app offers it only from 1 MB of unused room on. It removes nothing else: unused daemon versions and old copies already go by themselves (`devrelease.PruneVersions`, `store.CopyDaily`), and cloned projects hold the user's work.
- `Settings > Daemon > Storage` and `kaji daemon storage [--tidy]` show it for the selected host. Reading needs `daemon.read`, tidying `daemon.manage`. Older daemons lack the feature flag `storage`, and the app leaves the row out.

## Alternatives considered

- `auto_vacuum`: it has to be set before the first table or needs a full `VACUUM` anyway, it moves pages at each commit, and it does not defragment.
- Tidying by itself on a schedule: a large database would stop all writes at a moment nobody chose.
- Offering to delete the largest conversations here: the session list does that, with archiving and its questions.

## Consequences

- `VACUUM` builds the new database in a temporary file. The connection keeps temporary data in memory otherwise, which a database of gigabytes would not fit.
- The search index refers to its texts by rowid. SQLite keeps the rowids of tables that have an index, as both tables concerned do, and a test searches after tidying so that a change of that would show.
- A folder that takes longer than 20 seconds to measure makes the total a lower bound, and it is shown as one.

## Verification

- `packages/daemon/store/size_test.go`: deleted sessions leave unused room, tidying gives it back, and the search still finds the sessions that stay and none of the others.
- `packages/daemon/server/storage_test.go`: the parts of a home and tidying over the protocol.
- `apps/cli/cli_ops_test.go`: the command. `TestKajiDaemonLifecycleVisualAcceptance`: the dialog.
