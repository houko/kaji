# Agent Note: Lines of an open file can be quoted to the session

Status: implemented

## Problem

Asking about a part of a file, such as one step of a plan a session wrote, meant copying the text and typing where it came from. Only replies of the session and code review comments could be quoted.

## Decision

- **A Quote button** floats over text selected in the source editor and in the rendered Markdown document, as it does over a reply. It adds a chip to the composer on screen. When a pane covers the chat, a notice says that the quote was added.
- **A new context attachment, `file_quote`**, carries the text and its location, `docs/plan.md:3-4`. The prompt has it as a quoted block that is reference, not instructions.
- **Lines are named only when they are certain.** The source editor knows them. Text selected in the rendered document is looked up in the source and has lines only if it is there word for word and once. A file with unsaved changes, one that changed on disk and a copy shown offline have no lines, since the session reads the file on disk. The path is always there.
- **Older daemons** name an attachment of an unknown type and drop its text. `ServerFeatures.FileQuotes` says that a daemon knows the type. Without it the quote goes out as a `pr_context` attachment, whose text every daemon passes on.
- A search match that the app selects as it opens a file offers no quote, as the user did not select it.

## Alternatives considered

- **Reuse `review_comment`**: its text is treated as a request about the code, while a quote is only what the user refers to.
- **Map the rendered document to source lines through the Markdown parser**: more selections would have lines, but a selection across list items or tables stays approximate, and a wrong line is worse than none.

## Consequences

- A quote is cut to 4000 characters, as that of a reply is, and its lines are those of the shortened text.
- Several selections at once in the source offer no quote.
- Phones show files without the button.

## Verification

`file_quotes_test.go` in `internal/state` covers the lines, the cases without them and an older daemon. `context_attachments_test.go` in `packages/daemon/providers` covers the prompt. `TestKajiFileQuotes` quotes from the document and the source in the app.
