# Agent Note: The interface size scales every text but code with a size of its own

Status: implemented

## Problem

Settings > Appearance has offered an interface size of 13 to 16 points since the first version, saved the choice and never applied it. On phones and tablets the row was left out, since it did nothing there either.

## Decision

Each window sets the app's text scale to the system's text size times the chosen size over 14 (`AppState.InterfaceScale`, applied in `shell.Root`). The row shows on phones and tablets as well.

- **It multiplies the system's text size**: replacing it would shrink the text of a user who asked the system for a larger one. At 14 the factor is exactly 1, so nothing changes for anyone who never touched the setting.
- **It scales text, not the layout**: icons, spacing and column widths keep their size, as they do for the system's text size, and a phone's pages were already built to take that.
- **The file editor, diffs and terminals keep the code size**: a text whose size has a setting of its own shows at that size at every interface size, so that 13 points means 13 points and the terminal, which follows the code size by default, matches the diff beside it. The terminal draws its cells on a canvas that no text scale reaches. The editor and a diff are made of texts, so they get `AppState.CodeFontSize`, the code size with the interface scale taken out.
- **Every other text follows**: code in a conversation, the workflow editor, the output of tools and the phone's diffs never read the code size, so they belong to the interface.
- **A diff is built again when its size changes**: NSGo reads the font size of a diff or an editor once, so `atCodeSize` replaces the view. This only happens to a diff that is on show in one window while the size is changed in another, since Settings takes the place of the workspace in its own window. The file editor is not replaced, as that would drop its undo history: one open in another window grows with the interface and is back at the code size when it opens next.
- **Every window sets the scale**: it is one value for the whole app and each window computes the same one from the shared setting. The setting so keeps working in whichever window stays open.

## Alternatives considered

- **Scale the whole interface, as a browser's zoom does**: NSGo has no such zoom and plans none, and a zoomed 1280 point window would lose room that the panes need.
- **Let the code size grow with the interface**: the diff would then show at 14.9 points where the setting says 13, and beside a terminal at 13.
- **Scale the terminal as well**: a font size taken over from Ghostty or kitty would no longer be the one the user set there.

## Consequences

- At 16 points a line holds about an eighth less text, so long titles end in an ellipsis earlier.
- Changing the size drops the scroll position of a diff on show in another window.
- The setting needs an NSGo with https://github.com/nsgo-dev/nsgo/pull/6232. Without it an editor and a diff measure their rows and columns before the text scale. At 15 and 16 points the lines of a diff are then too tall for their rows, and macOS and iOS can leave them empty, while the caret, the selection and presses in the file editor land on other characters. macOS reports no text size of its own to an app, so on a Mac only this setting brings a scale other than 1. NSGo must therefore not go back to a version before that change.

## Verification

`TestKajiInterfaceSize` chooses 16, 13 and 14 points in Settings with two windows open, checks the laid out sizes in both, on top of the system's text size too, and that 14 brings the same layout back. `TestKajiInterfaceSizePhone` does the same on a phone. `TestDiffsKeepTheCodeSize` changes both sizes under a diff on show and checks that each line has a row as tall as itself. `TestTheFileEditorKeepsTheCodeSize` does so for a file opened at 13 to 16 points and presses on column 80. Both fail with an NSGo from before the change above.
