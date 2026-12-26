# Agent Note: Text of a web page is quoted in the message

Status: implemented

## Problem

Text selected in a file, an answer or a terminal goes into the message with Quote. In a page of the browser it had to be copied, and the session did not learn where it came from.

## Decision

- While text is selected in the shown page, the browser has the Quote button that the terminal has: in the toolbar on the desktop, over the page on a phone.
- The message gets the text as an excerpt with the title and the address of the page, marked as reference and not as instructions, cut to the same length as other quotes.
- The page only tells the app whether something is selected. The text is read when the button is pressed.

## Alternatives considered

- A strip of actions over the selection: it needs the place of the selection from the page, and it covers the text around it.
- A type of attachment of its own: it would need a newer daemon, and the daemon would do nothing else with it. The excerpts of a page's console go the same way.

## Consequences

- Text selected in a frame of another site inside the page is not offered.

## Verification

- `TestTextOfAPageIsQuoted` in `apps/kaji/internal/ui/workspace`, for the desktop pane and the phone page.
