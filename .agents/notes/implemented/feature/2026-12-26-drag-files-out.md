# Agent Note: Drag a file out of the app

Status: implemented

## Problem

Files could be dropped into Kaji, but not taken out: to attach something an agent made to a mail or to put it on the desktop, a user had to show it in the file manager first and drag it from there.

## Decision

- Rows of the file list (folders too), editor tabs and the file buttons below a reply can be dragged to another app. They offer the file itself through NSGo's `DragFiles`; the other app decides whether it copies or links.
- `AppState.DragOut` makes the drag, so the three places have one rule: only a workspace of this computer has something to drag. Files of a connected computer are not on this device, and "Save to this device" fetches them.
- The same drag dropped on the message box attaches the file, which that box already does with every dropped file.
- A drop of something on the folder it already lies in changes nothing. Before, a drop there always made a second copy with the next free name; now that rows can be dragged, a slip of the mouse would do that.

## Alternatives considered

- Fetching a remote file when the drag starts: the system asks for the files at once, and a large one would hold the drag.
- Moving files by dragging them inside the file list: a move while an agent works in the folder breaks its references. A drop on another folder copies, as a drop from outside does.

## Consequences

- Nothing on screen shows that a row can be dragged, as in the system's file manager.
- On the web there are no local files, so nothing can be dragged there.

## Verification

- The scenario `TestKajiExplorerDropFiles` drags a file, a folder and an editor tab and reads what they carry, and drops a file and a folder where they lie.
- `TestKajiFileReferences` does it with the file button of a reply.
