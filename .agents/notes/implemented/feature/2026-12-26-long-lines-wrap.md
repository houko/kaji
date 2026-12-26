# Agent Note: One switch wraps long lines

Status: implemented

## Problem

The desktop's four views of code (the file editor, the stacked diffs, git's own patch of a file and the window with a file's whole version) never wrapped. A long line could only be read by scrolling sideways, which in the Review pane also moves the other side.

## Decision

- One setting, `DiffReviewState.WrapLines`, kept as `kaji.wrapLongLines` and off at first, for all four views. The same button is in the editor's bar beside Find and in the Review pane's beside Refresh, where it does not add a row to a narrow pane as a check box did.
- The views take it as NSGo's `SoftWrapFunc`, so they wrap in place: undo steps, folds, expanded gaps and the line at the top of the view stay.
- The phone keeps wrapping always. It has no room for anything else.

## Alternatives considered

- Building the editor again with another `SoftWrap`: it loses the undo steps and the place in the text. `SoftWrapFunc` was added to NSGo instead (nsgo-dev/nsgo#6270).
- A setting per view or per file: the reason to wrap is the width of the window and the reader's habit, which are the same in all of them.
- A row in Settings: the need shows while reading, so the switch is where the reading happens.

## Consequences

- The same NSGo version keeps a conversation at its end while the message box grows (nsgo-dev/nsgo#6266), so Kaji needs nothing of its own for it.

## Verification

- `TestKajiWrapLines` switches in the editor with an unsaved edit, undoes the edit afterwards, and finds the diff following the same switch.
- `TestKajiTimelineHistoryWindow` grows the message box under a transcript at its end and under one scrolled up.
