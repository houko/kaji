# Agent Note: CSV files open as a table

Status: implemented

## Problem

Agents often leave their results as CSV. Kaji showed such a file as plain text, where columns do not line up and a quoted cell with a line break falls apart. Workbooks already had a grid.

## Decision

- `.csv` and `.tsv` get a preview like Markdown and HTML have (`state.PreviewKind`), with the text under Source. The choice is remembered for the file type, as for the others.
- `internal/delimited` reads the text with `encoding/csv`, tolerant of stray quotes and of records of different lengths.
- **The separator is found, not assumed.** Where the comma is the decimal mark, programs write a CSV with semicolons. The first 20 records are read with each of `,` `;` tab and `|`, and the one that gives the most records the same number of fields wins. A TSV always uses tabs.
- The first record gives the titles. Columns of numbers stand at the right. A cell longer than its column shows its whole text as a tooltip.
- **A search match selects its cell.** Search in all files and the phone's search in a file point to a line and a column of the text. The table finds the cell they are in, so opening a table instead of the text loses nothing there.

## Alternatives considered

- **Open CSV in the workbook viewer**: that one edits and saves through the workbook library, which would rewrite quoting and separators of the whole file.
- **Edit cells in the table**: the text under Source can be edited, and a change there keeps the rest of the file as it is.
- **A limit on the number of rows**: the table only builds the cells in view, and files too large to open are already refused.

## Consequences

- A file without titles shows its first record as titles.
- Replace works from the find bar as before, on the text.

## Verification

`TestParse` covers separators, quotes, line breaks and unequal records, `TestFind` and `TestTableSelectsASearchMatch` the way from a match to its cell, and `TestTableColumns` widths and alignment. `TestKajiTableFiles` and `TestKajiPhoneTableFile` open files in the app.
