# Agent Note: PDFs, videos, sounds and archives in Files

Status: implemented

## Problem

A session leaves a PDF, a recording or a build archive in the workspace, and Files said only that the file is binary. The file could be saved to the device first, up to 16 MiB, or found in the file manager when it was on the same computer.

## Decision

- **The platform shows what it can** (`editorMedia`): a video in the platform's player with its controls, and a sound in a small player. Nothing plays by itself. What the platform cannot open says so and offers another try.
- **A PDF is drawn in the app** by nsgo-office, no longer in the web view: [2026-12-27-pages-of-pdf-and-office-documents](2026-12-27-pages-of-pdf-and-office-documents.md) has the reasons.
- **An archive only lists its files**, from the directory at its end (`ListArchive`). Nothing is unpacked. It reads at most 4 MiB of that directory, which is some tens of thousands of files, and says so when there are more. Formats that are zip archives by another name, such as `.jar`, `.apk` and `.whl`, are listed too.
- **A file is read in parts** (`HostFile`). The daemon sends a part of a file (`FileBeginMeta.Offset` and `Length`), at most as much as one download, and only of a regular file at a path inside the workspace, as for a download. The app keeps the last 24 parts of 512 KiB and has the next one fetched ahead, so a film from another computer never lies in memory whole. A PDF does, as its viewer needs all of it.
- **Players get a local address** (NSGo's `audio/stream`): one that only this computer reaches, with a random path, open while the file is on screen. The file moves through the app's own connection to the computer, so it works through a relay and a tunnel too.
- **A file that changes is shown anew**, as its size and revision open another reader. A part that arrives from the new version before that ends the read instead of mixing the two.
- **Older daemons** (`ServerFeatures.FileRanges`) send files up to 16 MiB whole as before. For larger ones the app asks to update Kaji there.

## Alternatives considered

- **Download the file first**: the user waits for all of a film to see its start, and phones may lack the room.
- **Serve the file from the daemon by HTTP**: another door into the workspace, which relays and tunnels would have to carry.

## Consequences

- A browser shows no PDF and cannot reach the local address, so there the file can only be saved, up to 16 MiB.
- Which videos and sounds play depends on the platform's own decoders, on Linux the GStreamer plug-ins.
- `.tar.gz` archives are not listed, as they have no directory: listing one means reading all of it.

## Verification

`range_test.go` covers the limits of a part and paths out of the workspace. `host_file_test.go` covers reading in parts, what stays in memory, files that change, lost connections, and archives that are damaged or too long. `TestKajiMediaFiles` opens each kind from the file tree, with a video larger than one download, headless and in a real window. `TestKajiMediaFilesPhone` lists an archive on a phone.
