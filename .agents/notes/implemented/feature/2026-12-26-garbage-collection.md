# Agent Note: The daemon collects its own garbage

Status: implemented

## Problem

A Mac that ran sessions around the clock was down to 1.8 GB of free disk space. 28 daemon builds took 3.7 GB, because `PruneVersions` kept every build for a day and a rollout installs one per merge. Worktrees took 12 GB. Build caches grow back after they are emptied by hand, since Go only drops entries that were unused for five days. Automatic placement passes over a host with less than 10 GB, so the computer stopped getting work until somebody cleaned up.

## Decision

The daemon that serves a home collects every 6 hours, at once when a disk it uses has less than 15 GB free, and when `kaji gc` asks. `server/gc.go` holds the schedule, the report and the record in `gc.json`; package `gc` handles caches and temporary files. The `gc` section of `config.yaml` has the thresholds.

- **Daemon builds**: `devrelease.PruneVersions` keeps the selected build and the one before it (the newest two when none is selected), what the `kaji` link names and what a process runs from. A build is safe for an hour after its installation. Only the newest is safe for a day, because a busy daemon may still have to switch to it.
- **Worktrees**: the evaluation of workspace cleanup decides, in a mode of its own (`cleanupMode.gc`) that matches archived workspaces and those whose pull request was merged, which [another note](2026-12-27-a-merge-removes-the-worktree.md) covers. Every protection applies: uncommitted and unpushed work, files that exist only there, nested repositories, running sessions, pins and projects with cleanup off. Garbage collection never forces.
- **Build caches**: `gc.PruneCache` removes the least recently used entries of the Go cache and of golangci-lint's, which has the same layout. It only touches files named like cache entries. Entries used within 2 hours stay, because Go refreshes the time of an entry at most hourly and a build may be reading it. A grace of four hours was tried first and left 47 of 86 GB in the cache of a busy Mac, whose limit was 20.
- **Temporary files**: a list of names that one operation creates and removes itself, so an old one was left by a killed process. Files that a session, a worker or a user may still need, such as `kaji-mcp-*` and `kaji-demo-*`, are deliberately not on it.
- **Low disk**: the threshold is above the one of placement, so that space is freed before the host loses work. Caches come last and give up only what is missing to one and a half times the threshold. A disk that stays low is tried again every 30 minutes.
- **Reporting**: the daemon status, `kaji control status` and the event `host.gc` carry the last collection that freed something. A collection that found nothing is no event.
- **Only a serving process collects by itself**: `server.Start` does not, `StartGC` does. Tests and embedded daemons would otherwise empty the caches of the computer they run on.
- **Settings are local**: `gc` is `json:"-"` like `event_webhook`, so no client can make a daemon delete more, and an older app that saves the settings does not reset it.

## Alternatives considered

- **Switch on the inactivity rule of workspace cleanup by default**: it needs no new rule. It also acts on workspaces that are not archived, and it is off because deleting those is the user's choice. An archived workspace was put away already.
- **`go clean -cache` when the cache is too large**: one line, and Go's own. It throws away what the next build needs, so every session on the host starts cold at the moment the disk is short.
- **Rely on Go's own trim**: it needs no code. It has no size limit, only its fixed five days, within which the cache reached 80 GB on this computer.
- **Remove `go/pkg/mod` as well**: it is large too. It holds sources that debuggers and editors have open, and its files only come back with network access.
- **Keep the pruning loop of the CLI beside the new one**: a smaller change. Two owners of one directory would have different grace periods, and what the old one freed would be in no report.
- **A table in the database for the record**: it is where cleanup receipts are. The status needs one record only, and a file needs no migration.

## Consequences

- A host settles at two builds, plus one that waits, and about 20 GB per cache, without anyone looking.
- A worktree that nobody archived and whose work was not merged stays, however old; for those there is the inactivity rule of workspace cleanup.
- After a low disk the first builds are slower.
- A cache stays above its limit when more than that was used within two hours. The report says by how much.
- A build that runs for more than an hour can lose an entry it still needs and fail; running it again builds the entry anew.
- The freed bytes are the sizes of the files. Snapshots and clones of the file system can keep space in use, so the report also has the free space before and after.
- With `gc.auto` off, old daemon builds stay as well, which were removed hourly before.
- On a computer with several daemons, each one prunes the shared caches by its own limit, so the smallest one counts.

## Verification

`TestPruneVersionsOfABusyDay` has 28 builds of one day. `TestGarbageCollection` runs a dry run and a collection over every kind, with worktrees that are clean, dirty, unpushed, recent, not archived or hold an ignored file. `TestGarbageCollectionOnALowDisk` lowers the free space. `TestPruneCache*` and `TestPruneTemp` cover what is not theirs to remove. `TestCLIGC` runs the command. A nearly full disk was only simulated.
