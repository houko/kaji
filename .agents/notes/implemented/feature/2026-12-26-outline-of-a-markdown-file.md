# Agent Note: A long Markdown file has an outline

Status: implemented

## Problem

Plans and notes that sessions write run to many screens. The viewer showed them as one long page: finding a section meant scrolling, and the table of contents at the top of a README did nothing, since a link to a heading opened nothing.

## Decision

A Markdown file with three headings or more shows them in a column beside the text. Pressing one brings that section to the top, the section being read is marked, and a button beside the preview's switch hides the column for good. On a phone the file's menu opens the same list in a sheet. A link to `#anchor` goes to that heading.

- **NSGo finds the headings** (`textview.Headings`): the view already parses them, so the outline follows the document while a session writes it, and Kaji reads nothing a second time.
- **The column needs a pane of 620 points**: below that the text would be squeezed into a strip, and the column leaves without losing the choice.
- **A pressed section stays marked until the reader scrolls**: the last ones are too short to reach the top, so going by position alone would mark another.

## Alternatives considered

- **Cut the document into a view per section**: selecting across sections and footnotes would break.
- **A menu instead of a column**: it hides where in the document the reader is.

## Consequences

- Source view has no outline; it is a property of the rendered document.
- Headings in closed details are listed and do nothing until the details are open.

## Verification

`TestKajiDocumentOutline` opens sections from the column and through a link and hides the column. `TestKajiDocumentOutlinePhone` opens one from the file's menu.
