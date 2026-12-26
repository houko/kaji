# Agent Note: Text selected in a terminal can be quoted to the session

Status: implemented

## Problem

Asking about an error in a terminal meant copying it and pasting it into the message, where the session could not tell the output from what the user wrote. Files and replies already had a Quote button.

## Decision

- **Quote is in the menu of a terminal pane**, grayed out without a selection, and a **Quote button** shows in the terminal's toolbar while something is selected. The phone's app [has no terminal](../architecture/2026-12-26-the-phone-is-a-project-of-its-own.md). Both add a chip to the composer on screen, and a notice says so when a pane covers the chat.
- **A new context attachment, `terminal_quote`**, carries the text and the terminal's title. The prompt has it as a quoted block that is reference, not instructions.
- **The text is what copying would give**: wrapped lines are joined and spaces at the end are gone. NSGo and its terminal workspace return it without going through the clipboard.
- **Older daemons** get the quote as a `pr_context` attachment, as they do for a quoted file. `ServerFeatures.TerminalQuotes` says that a daemon knows the type.

## Alternatives considered

- **A button that floats at the selection, as in the editor**: a terminal scrolls and redraws under its selection, and the button would cover output that is still being written.
- **A key of its own**: a terminal needs its keys for the program in it.

## Consequences

- A quote is cut to 4000 characters from its start, as that of a file is.
- The button follows the pane that has the keyboard focus. Selecting in a pane gives it the focus.

## Verification

`file_quotes_test.go` in `internal/state` covers the attachment and an older daemon, and `context_attachments_test.go` in `packages/daemon/providers` the prompt. `TestKajiTerminalQuotes` quotes in the app.
