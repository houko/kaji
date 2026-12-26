# Agent Note: Going back to a message shows what happens to the files

Status: implemented

## Problem

Going back to a message offered three ways, conversation, files or both, for every message. Taking the files back overwrites whatever the folder holds now, also what the user or another session changed since, and nothing said which files that were. A message without a checkpoint, such as one sent outside a Git repository or into a running turn, offered the files too and failed after the press.

## Decision

`session.rewind.preview.request` answers what taking the files back to a position would do, and changes nothing.

- **The files** come from a comparison of the checkpoint with a snapshot of the folder as it is, made the way checkpoints are (`git.RestorePreview`). A file that differs is overwritten and has its line counts, one that is gone comes back, and the ones created since are only counted, as `git restore --overlay` leaves them. The list is limited to the session's folder like the restore, and to 200 files with the full count beside it.
- **Why not** is a reason: there is no checkpoint for that point (or Git no longer holds it), or the message was sent into a running turn. It is the answer of `rewindTarget`, which also guards the rewind itself, so the two cannot disagree.
- **The app** asks when the choice opens. It disables the ways that take files back when there is a reason, says which, and then goes back with the conversation only. Otherwise it lists the files below the choice. The phone's two sheets do the same.
- **The command line** names the files in its question, and `kaji session rewind --dry-run` lists them.

A daemon that does not know the request leaves the choice as it was, so nothing waits for the answer.

## Alternatives considered

- **The stat of the turn's own diff**, which each turn already stores: it says what the agent changed in that turn, and not what later turns, other sessions and the user changed, which is what gets lost.
- **Taking away files created since**: the checkpoint cannot tell a file of the agent from one of the user, so a rewind keeps them and the list says how many there are.

## Consequences

- A preview writes the folder's current state into Git's object store, like a checkpoint, and nothing pins it, so Git's own cleanup removes it.
- Files change between the preview and the press when something else works in the folder. The rewind then does what it says for the state at that time.

## Verification

`TestRestorePreviewNamesWhatRestoringWrites` compares the preview with what a restore does in a subfolder, `TestRewindFilesRefusesATurnWithoutItsOwnCheckpoint` and `TestRewindingFilesToASteeredMessageIsRefused` cover the reasons, and `TestKajiRewindShowsFiles` runs the desktop dialog and the phone sheet.
