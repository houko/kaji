# Agent Note: Deleted files go to the trash of their computer

Status: implemented

## Problem

"Delete" in the file list and `kaji file delete` removed a file or a whole folder for good. New files of a session are often in no commit yet, so a wrong press lost work that nothing could bring back, also on another computer whose files the user only sees through Kaji.

## Decision

- **The daemon moves the entry to the trash of its own computer**, and the question before it says so, with the name of the computer when it is another one. On a Mac the system does it (`NSFileManager trashItemAtURL`), which knows the trash of each volume. On Linux `packages/daemon/trash` follows the trash specification of freedesktop.org, so the file manager of a desktop lists the entry and can put it back.
- **Undo follows right after**, in the notice and with Command+Z or Ctrl+Z, as for an archived workspace. The daemon remembers the last 200 entries until it ends. Restoring never takes the place of something that is there by now.
- **Nothing is deleted instead.** An entry that cannot go to the trash stays, and the question comes again with the reason, this time about deleting it for good. `kaji file delete` stops with the reason and names `--permanent`.
- **An entry is renamed, never copied.** On Linux another file system uses the trash at its own top folder.
- **Hosts say what they can do** with `ServerFeatures.Trash`. For an older host the app asks about deleting for good as before, and the command refuses without `--permanent`. An older app deletes for good on a new host, as its question says.
- A process whose `HOME` is not the user's own, such as a test, uses the trash folder in that home.

## Alternatives considered

- **`github.com/hymkor/trash-go`** (MIT) — small and without cgo, but it writes a percent sign in a path as `%%`, which the specification does not know, takes the error of the Windows call from the wrong place and leaves out macOS.
- **`github.com/Bios-Marcel/wastebasket`** — follows the specification with care, but it has the MPL license, and on a Mac it asks Finder by AppleScript, which needs a permission and makes a sound.
- **A trash folder of Kaji's own** — works the same everywhere, but nobody would look for a lost file there, and Kaji would have to empty it.

## Consequences

- Deleting does not free space until the trash is emptied. On a server without a desktop that is `~/.local/share/Trash`; `--permanent` frees it at once.
- Windows still deletes for good and says so before. Its recycle bin silently drops what is too large for it, and nobody could try the code there.
- "Discard" of a new file in Changes still removes it with `git clean`.

## Verification

`packages/daemon/trash` covers names that are taken, folders, links, a missing parent folder and restoring, `packages/daemon/files` the root, Kaji's own database and an entry the trash does not take, `TestCLIDeleteLinkToFolder` the command, and the file list part of `TestKajiAcceptPanes` deleting with Undo.
