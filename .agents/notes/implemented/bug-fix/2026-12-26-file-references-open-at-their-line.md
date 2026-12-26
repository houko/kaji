# Agent Note: File references open at their line, and only inside the workspace

Status: implemented

## Problem

A reply names files as `ferry.go:120-122`, `#L60` or an absolute path. The app read the line and then dropped it on the way to the editor, so every reference opened at the top of the file. Columns and the end of a range were never kept. A document such as `plan.md` opens as its preview, which has no lines at all.

It was also open what a reference to a file outside the workspace does.

## Decision

- **One type carries the place.** `chatview.Link` holds a `Place` (line, column, end). `chatview.FileReference` reads a path as text writes it, `ClassifyLink` reads a link's address, and both end in `AppState.OpenFileReference`. A new place that shows a reference must go through it.
- **The editor selects what is named**: a line, the rest of a line from a column on, or a range. A line past the end of the file selects the last one, because the file may have changed since.
- **A place shows the source.** `AppState.sourceViews` makes that one open file show its source. The remembered choice per file type does not change, and opening the file without a line shows the preview again. Search matches use the same path.
- **The daemon alone decides what can be read.** The app makes a path inside the workspace relative and sends any other as it is. The daemon refuses what leaves the workspace, and the app says so. The app must never answer such a reference by reading with another working directory, although the daemon would accept that from a session with full access.
- **The menu leaves out what cannot work.** A file outside the workspace has no place in the file tree and is offered neither to an external editor nor to the file manager. On a host reached through SSH only the VS Code family is offered, and on other remote hosts no editor is.

## Alternatives considered

- **Refuse outside paths in the app**: saves a request. The app cannot resolve links on the host, and a workspace under a link such as `/tmp` on macOS is named by both paths, so it would refuse files the daemon reads.
- **Read an outside file from its own folder**: a reference to a sibling repository would just open. It makes text in a reply decide what the app reads.
- **Switch the file type to source**: no extra state. One reference to a line of a document would change how all documents open from then on.

## Consequences

- A reference to a file that is gone still shows an error only when it is pressed. Nothing checks the file before.
- The IntelliJ family opens the line without the column, since its command counts columns in another way than the reference.

## Verification

`file_reference_test.go` in `state` and in `ui/workspace` cover the place, the selection and the source view, `TestExternalEditorsOpenFilesAtALine` the commands of the editors, and `TestKajiFileReferences` the whole way from a reply to the editor and the refusal of the daemon. Opening a real external editor was not tested.
