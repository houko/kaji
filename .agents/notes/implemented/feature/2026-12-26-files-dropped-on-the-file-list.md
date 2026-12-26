# Agent Note: Files dropped on the file list are added, never put over others

Status: implemented

## Problem

A file from this computer could be attached to a message, but not put into the workspace. On another computer there was no way at all short of a terminal and `scp`.

## Decision

- **The place under the pointer decides.** A drop on a folder goes into it, on a file next to it, and anywhere else on the panel into the workspace. While files are dragged the folder is marked and named at the bottom of the panel. "Add files…" in the panel and in a folder's menu do the same without dragging.
- **Nothing is replaced.** The daemon creates each entry only where nothing is, and takes the next free name otherwise, `notes (2).txt`. A folder whose name is taken becomes a new folder too, so two folders are never mixed. The daemon chooses the name, since only it can do so without a gap in which a session writes the same file.
- **The upload has its own flag**, `FileBeginMeta.Add`, which hosts advertise as `ServerFeatures.AddFiles`. An older host would overwrite the file, so the app says that the host is too old instead of sending it.
- **The workspace is opened as an `os.Root`.** No link in it leads a new file out of it, which the lexical check of the older operations does not promise.
- **Files are streamed on both sides**, up to 512 MB each. The daemon writes them where they belong as they arrive and removes one that ends early, is stopped or loses its connection.
- **A copy reads everything it holds first** and refuses more than 2000 files, so that a `node_modules` is not half there. Links inside a dropped folder are left out and counted, because they may lead anywhere on this computer. `.DS_Store` is left out in silence.
- **What did not arrive stays in the panel** with its reason, "Try again" and "Dismiss", as a failed upload stays with its message. Nothing is tried again by itself. A copy goes on when the user opens another workspace, and says there how it ended.

## Alternatives considered

- **Ask before replacing**: the usual dialog of a file manager. It has to be answered for each file, and the answer may be wrong by the time it arrives, while a second name can be put right at any time.
- **Pack a folder into one archive**: fewer round trips. One unreadable file would then fail all of it, and the daemon would have to unpack what a client sends.
- **Several files at once**: faster for many small ones. Uploads share the connection with everything else the app does, so one after the other keeps it responsive.

## Consequences

- A copy that was stopped keeps what had arrived.
- Dropping a file of the workspace on its own folder makes a second one, as copying does.
- `core.FileFromURL` of NSGo does not open folders, so `droppedPath` reads the path from the URL of the drop.

## Verification

`add_test.go` in `packages/daemon/files` covers names, links and files that end early, `TestClientAddsFiles` the transfer, `TestFileCopies`, `TestFileCopyLimits` and `TestDroppedPath` what the app reads and how it tries again, `TestFileDropNamesTheFolder` where a drop goes, and `TestKajiExplorerDropFiles` the panel.
