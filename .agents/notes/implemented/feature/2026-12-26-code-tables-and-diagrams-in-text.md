# Agent Note: Code, tables and diagrams in every text

Status: implemented

## Problem

A reply on the desktop showed its code in one color and without a way to copy a single block. Tables could only be copied by selecting them. A wide table or a large diagram was read through a narrow column. The preview of a Markdown file showed formulas and diagrams as their source, and front matter as a rule and a heading. Each view of Markdown set its own options, so the ones that were forgotten looked different.

## Decision

- `internal/ui/reading` prepares a `ui.TextView` for every view of Markdown: `Text` adds the highlighter that comes with NSGo, formulas and diagrams, the code font of the settings, and the buttons of code, tables and diagrams. What a view sets itself stays, so the phone keeps its column for the copy button.
- With a pointer the buttons lie over their block and show while the pointer or the keyboard is in it. On a phone a table has one button in a line of its own, as nothing can rest over it.
- A table is copied as HTML and as text with tabs, so a spreadsheet, a document and a plain field each take what they can.
- Tables and diagrams open in the picture viewer, whose `state.Picture` can now draw itself, so there is one way to look closer.
- Diagrams use the colors of the app.
- `Document` shows front matter as names and values in the order they are written. YAML that cannot be read is shown as it is.

## Alternatives considered

- The options in each view: this is how they came to differ.
- Buttons that always show: a reply with several short blocks would be full of them.

## Consequences

- `frontmatter.Ordered` in `packages/daemon` reads front matter in its order, next to `Fields`.
- A new view of Markdown passes its `ui.TextView` through `reading.Text`.

## Verification

- `TestTextCopiesAndOpensItsBlocks` and `TestDocumentShowsItsFrontMatter` in `internal/ui/reading`, `TestOrderedKeepsTheOrder` in `packages/daemon/frontmatter`.
- The scenario `TestKajiCodeInReplies` on the desktop and on a phone.
