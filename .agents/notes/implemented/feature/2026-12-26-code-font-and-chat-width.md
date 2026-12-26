# Agent Note: A font for code and a width for conversations

Status: implemented

## Problem

Kaji let the user set the size of code but not its font: only terminals had a field for a font's name, and files, diffs and the code in replies were always in the system's monospaced font. People who read code in a font of their own in every other tool could not here. A conversation was also never wider than 760 points, or 640 beside another one, so on a wide screen code and tables wrapped or scrolled next to empty space. The file editor in addition ignored the code size.

## Decision

- Appearance has "Code font", a searchable list of this computer's monospaced fonts. `AppState.CodeFamily` is the one place that turns the choice into a family list, with the system's monospaced font behind it, so a font that was removed or lacks a character still shows text.
- It is used where code is read: the file editor, diffs, versions of a file, code in replies and in Markdown previews, tool output, the workflow editor and terminals. A terminal's own font still wins, and its field shows the code font while it is empty.
- Paths, branch names, hashes and counts in the interface stay in the system's font: they are labels of the app, sized to fit their rows.
- "Chat width" is Standard, Wide or Full width. `ChatUXState.ColumnWidth` is used by the conversation and by everything lined up with it, the composer and the cards above it.
- The file editor follows the code size.
- Phones have neither: a conversation there fills the screen, and the system does not tell an app its fonts.

## Alternatives considered

- A field for the font's name, as terminals have: any font could be named, but a typing mistake shows nothing, and a list needs no knowledge of names.
- Replacing the theme's monospaced font for the whole app: labels in narrow rows would change their width with the user's font.
- A width in points: a number says little before it is tried, and three choices cover a laptop, a large screen and tables.

## Consequences

- A font is listed only when the system calls it monospaced and it has the letters A and a. Systems call fonts of emoji and symbols monospaced too, which would show no code. The terminal's field still takes any name.
- A view that is open in another window takes a new font or width when it opens next, as with the code size.
- The file editor's text is a point larger than before with the default code size of 13.

## Verification

- `TestCodeFamily`, `TestMonospacedFonts`, `TestTerminalTakesTheCodeFont` and `TestChatWidth` in `apps/kaji/internal/state`.
- `TestPhoneLeavesOutTheChatDisplay` in `apps/kaji/internal/ui/screens`.
- The scenario `TestKajiCodeFont` chooses both in the settings and finds them in a session.
