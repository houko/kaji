# Agent Note: One file with the daemon's data for another computer

Status: implemented

## Problem

A user who changes computers, or wants a copy outside this one, had only copies of the database in the daemon's own home (`kaji daemon backup`). They lack the settings, the saved keys and the bots, and a copy put into another home takes the paired devices and connected computers of the first one along.

## Decision

- `kaji daemon export <file>` writes the database, `config.yaml`, `secrets.key`, `bots/` and `agent-sessions/` to a tar.gz inside age's password encryption. There is no unencrypted form: the file holds the key that opens every saved secret. The first entry is a manifest with the format, Kaji's version, the time and the daemon's server ID.
- What belongs to one computer never leaves it: the server ID, the key pair, the daemon's password and address, who may reach it, paired devices, connected and rented computers, plugins and the settings listed in `datafile.hostSettings`. The rows are deleted and the database is vacuumed, so they are not in free pages either. An import takes them from the computer it runs on.
- `kaji daemon import <file>` needs the daemon stopped and holds its instance lock. It unpacks and checks everything beside the home's own data first, refuses a file from a newer Kaji, asks, and then only renames. The replaced data goes to `backups/before-import-<time>` as it was, and `kaji daemon import --undo` swaps it back.
- A file from another daemon comes in with its schedules, bots, boards, goals and workflow runs stopped and without its waiting messages, since the first computer still has them and would do the same work. `--moved` says that it does not run any more, and leaves them on.
- The cloud and proxy keys of the computer are sealed again with the key of the file, which replaces the old one.

## Alternatives considered

- Leaving the keys out when no password is given: two kinds of files, and the settings of the agents are sealed with the same key, so such a file would come without any agent account.
- Merging with the data that is there: projects and sessions have no meaning for "the same" across two computers.
- `kaji daemon backup restore` for the way back: it brings back only the database, which does not fit another `secrets.key`.
- Skills: they are in folders that other agents share, outside Kaji's home.

## Consequences

- New dependency: `filippo.io/age` v1.4.0 (BSD-3-Clause), the format's reference implementation, so the file can also be opened with the `age` command.
- `datafile.hostSettings` and `hostTables` in the store have to be extended for a new setting or table that is about one computer.
- Each import leaves one folder in `backups`, which nothing deletes by itself.

## Verification

- `packages/daemon/datafile`: moving to another computer with and without `--moved`, undo and undo again, what is in the file, and refused files (wrong password, cut off, newer, entries that do not belong in it).
- `TestCLIDaemonDataFile` runs the commands around real daemons.
