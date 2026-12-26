# Agent Note: Files move within the file tree

Status: implemented

## Problem

A file could only be moved by renaming it and typing its whole new path. A row dragged onto a folder of the same workspace made a copy there and left the original.

## Decision

- A row is dragged onto a folder, onto a file for the folder it is in, or onto the panel for the workspace itself. On this computer the row is a real file for every app, so it comes back as one: a drop whose files all lie in the workspace moves them, and files from elsewhere are copied as before. On another computer the tree has a drag of its own.
- The menu of an entry has Cut, and folders have Paste while an entry is cut. A line above the tree names it, with a button for the top level. This is the way without a mouse.
- Nothing is replaced: a name that is taken stays where it is and the reason is said. A folder does not go into itself.
- An open file stays open at its new path with what was typed in it, also in a moved folder. Renaming now does the same, on the phone too; before, the old tab stayed and showed a file that was gone.
- A notice names the folder and offers Undo.

## Alternatives considered

- Asking before each move, as some editors do: Undo costs nothing when the move was meant.
- One drag for both kinds of computer: it would no longer carry a file to another app.

## Consequences

- A file dragged from the file manager into its own workspace is moved, as the file manager would. Duplicate still makes a copy.
- The daemon needs nothing new; a move is a rename to it.

## Verification

- `TestCanMoveFile`, `TestFollowMovedFolder` and `TestOwnFiles` in `apps/kaji/internal/state`.
- `TestKajiExplorerMoveFiles` and `TestKajiExplorerDropFiles`.
