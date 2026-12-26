# Agent Note: PDF and Office documents show as their pages

Status: implemented

## Problem

A PDF opened in the platform's web view, which Android does not have for PDFs. It asked for no password in Kaji's words, and Kaji's search, outline and zoom did not reach into it. Office documents opened only in Kaji's editor (`internal/office`), a column of paragraphs, tables and pictures without pages, slide layouts, charts, headers or footers. What a session wrote could be corrected there, but not judged by its look.

## Decision

The pages come from [nsgo-office](https://github.com/nsgo-dev/nsgo-office), in `internal/ui/workspace/document_view.go`. The editor stays.

- **Reading and editing are two views of one tab.** nsgo-office only reads and `internal/office` only edits, so an Office tab has the switch that Markdown files have, remembered per format. Word documents and presentations open as pages, and workbooks in the editor, because its grid calculates and its cells take input.
- **The pages show unsaved edits.** `office.Reading` writes the document with the tab's edits into memory and gives that to the viewer.
- **A workbook gets the results it lacks.** The viewer calculates nothing, while files written by programs other than Excel often have no results, and Kaji drops them with every edit. `office.Reading` calculates them within the limit of the editor and puts them in place of the formulas. Such bytes are for the viewer only: saving never uses them.
- **One set of controls for all formats**, built on the interfaces of the root package. The pane's find bar drives the viewer's search. On phones the pages are zoomed with two fingers, and the outline and the zoom buttons are left out.
- **Links** go through `chatview.ClassifyDocumentLink`, as those of Markdown documents: web links and files of the workspace open, nothing else.
- **The browser build does without it.** nsgo-office is private and the repository is public, so the web build and the Docker image have to compile without access. `document_view_js.go` leaves Office documents in the editor and PDFs to be saved, and the Dockerfile puts an empty module in its place, as for nsgo-voice.
- **Trusted builds read the module with `NSGO_OFFICE_READ_TOKEN`**, in the action `private-modules`. `release-on-main.yml` starts no release while the secret is missing, so no version is used up.

## Alternatives considered

- **Replace the editor**: one implementation of each format instead of two, and 7,700 lines less. nsgo-office is read-only by design, so correcting a cell or a sentence would need another program.
- **Keep the web view for PDFs**: it adds nothing to the size of the app and reads a large file in parts. It leaves Android without PDFs and each platform with other controls.
- **Pages for workbooks by default**: charts and merged cells show at once. A click into a cell would then not edit it, which is what a workbook is mostly opened for.
- **Show formulas without results as empty**: no calculation before the pages show. A workbook made with openpyxl would then look as if its totals were missing.
- **Require the module in the browser build too**: Office pages work in a browser. Nobody outside could then build the image. This is worth another look when nsgo-office is public.

## Consequences

- A PDF is read whole, up to the 512 MiB the viewer takes, where the web view read it in parts.
- Windows and Linux apps carry PDFium, about 10 MB, or 4 MB compressed.
- Building the desktop or phone app needs read access to a second private module.
- The module's path is `github.com/oneo-dev/nsgo-office`, the organization it moved from. Go follows GitHub's redirect, and `go.sum` pins what it gets.
- Lines and pages may break elsewhere than in Word or PowerPoint, and what the viewer cannot draw is a crossed box. Its README lists both.
- `.xlsm`, `.pptm`, `.ppsx` and Office files over 16 MiB stay closed, as before: a tab holds an Office document whole, for its editor.

## Verification

`reading_test.go` covers results that are missing, wrong after an edit or not to be calculated, and files that are left alone. `TestKajiOfficeDocuments` goes between the pages and the editor of each format and finds an unsaved edit in the pages. `TestKajiMediaFiles` covers the search, the outline, the password and a damaged file of a PDF, and `TestKajiPDFPhone` a phone. All run headless and with `nsgo test -target macos`, which takes the pictures.
