# Agent Note: Each open file has an editor of its own

Status: implemented

## Problem

All source tabs shared one editor, which took the text of the next file as a change from outside. The editor carries its undo steps, its selection and its scrolling through such a change. So undo in one file could take back what was typed in another, where both have the same text around it, and a file never came back to the place where it was left.

## Decision

- **`editorSurface` builds the editor again for each `state.EditorFile`**: host, workspace and path. The revision is not part of it. A file that is read again after a session wrote it keeps its editor, its undo steps and its place.
- **`ShellUIState.EditorPlaces` holds the scrolling and the selection of each file** while the app runs. The editor writes them as they change and not on cleanup, when its `Ref` can already belong to the next editor.
- **A place that is asked for wins**: a search match or a reference to a line (`EditorReveal`) comes before the remembered place.

## Alternatives considered

- **Clear the undo history on a change of file** (`Ref.ClearHistory`): smaller, but the app has to know when the shared editor has taken the new text, and the selection and scrolling still need their own memory.
- **Keep every editor mounted**: undo would survive a change of tab. Each open file would then hold its text, colours and rows in memory.

## Consequences

- Undo steps are gone after a change of tab.
- With several selections only the last one comes back. Folds do not come back.
- Places are not saved with the layout, so files open at the top after a restart.

## Verification

`editor_place_test.go` covers the place, a file read again, a place that is asked for and undo after a change of file. `TestKajiFilePlace` goes to another file and back in the app.
