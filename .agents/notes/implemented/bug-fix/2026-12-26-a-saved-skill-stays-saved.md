# Agent Note: A finished save of skills is never restored from its backups

Status: implemented

## Problem

Saving the choice of skills backs up the folders it changes and records them in a journal. When the save is complete, the backups are deleted together with the journal. The journal still said that the save was under way, so a daemon that ended during the deletion put the folders back at its next start, from backups that were partly gone. When a backup could not be deleted, the journal was deleted all the same, and recovery, which leaves folders without a journal alone, never came back for the rest.

## Decision

- **The journal has a third phase, `done`**, written before anything is deleted, after a save as well as after a rollback. Recovery restores folders only for `converging`, and deletes the backups of every other phase.
- **The backups are deleted first and the journal last**, so whatever is left can still be recognized and is deleted by the next recovery.
- **The journal is replaced atomically**, so a daemon that ends while writing it leaves the previous phase and not an unreadable file.

## Alternatives considered

- **Rename the folder to a name that means "to be deleted"**: one step instead of a phase, but recovery would need a second rule for folders without a journal, and a rename fails on Windows while a file in the folder is open.
- **Leave folders behind and delete old ones by age**: they hold copies of the user's skills, which should not pile up.

## Consequences

- A save writes the journal once more.
- When the journal cannot be written, for example on a full disk, the deletion is tried anyway. Only an interruption at that moment has the old problem.
- An earlier version deletes a `done` transaction, as it does for a phase it does not know.
