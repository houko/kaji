# Agent Note: The find bar of a file goes through the matches

Status: implemented

## Problem

The find bar of the desktop editor said how many matches a file has and nothing else. No match was marked, there was no way to the next one, and Replace changed the first match of the file, which often was not on screen.

## Decision

- **The editor owns the matches.** `editorFind` in `ui/workspace/editor_find.go` holds the editor's `Ref`. The bar only sends it the query and the commands. The editor marks the matches, moves between them and replaces as its own edits, so undo takes a replacement back.
- **The count stays ours.** The editor counts long files in the background and stops at 10,000 matches. `countCaseInsensitiveMatches` is exact at once and follows the same rule: literal, ignoring case, without the spaces around the query (`findQuery`).
- **Typing goes to the first match** from where the editor is, so there is a current match to replace. Without one, such as after a click in the text, Replace only shows the next match. It never changes text that is not selected on screen.
- **Opening the bar** takes a selection of one line as the query and gives the field the keyboard. Closing it, also with Escape, gives the keyboard back to the editor. This hangs on `PaneFindOpen` changing, not on the bar appearing, because the bar also comes back when the user returns from a preview.
- **Only the source has a find bar.** Previews, tables, pictures and Office documents have no matches to show.
- A match is no selection of the user, so it offers no quote.

## Alternatives considered

- **Reveal matches through `EditorReveal`**, as the phone does: no marks, and the place of the current match has to be kept beside the editor's own selection.
- **Replace in the text of the app**, as before: the editor takes it as a change from outside, which undo leaves alone.

## Consequences

- Text that comes back from the editor has `\n` at every line end. Replace now goes through the editor, so `withLineEndings` restores `\r\n` in files that use it everywhere. This also stops typing from changing every line of such a file.
- Replace All changes 10,000 matches at a time, the most the editor finds. The count shows what is left.
- The phone keeps its own bar, and Replace there still changes the first match.

## Verification

`editor_find_test.go` covers stepping, wrapping, replacing, undo, the keyboard, the selection as query, previews and line endings. `TestKajiFileFind` finds, replaces and saves in the app.
