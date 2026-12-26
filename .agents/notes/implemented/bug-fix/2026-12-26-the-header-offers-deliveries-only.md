# Agent Note: The header offers deliveries only

Status: implemented

## Problem

While a permission or a question waited, the button at the top right of the workspace said Approve or Answer. Pressing it opened the chat pane, so in the chat it did nothing. The request already had its card above the composer, under every pane. A running session had two Stop buttons.

## Decision

The button is hidden while its step would answer or stop the session (`ShipStep.AboutSession`), in the header and in the Git pane. The ▾ menu stays.

- **The shortcut** (mod+g) selects the card of the session on screen and gives it the keyboard. It never answers, because the user may not have read the request.
- **Stop stays where the composer shows none**: over the design pane, which hides the composer, in the Git pane while the tool details are closed, and while a draft or an attachment turns the composer's Stop into Send.
- **A delivery keeps its button** while it runs, after it failed and while it asks for confirmation. The confirmation is anchored on the button.
- **The command center** leaves out its Ship row in the same cases. It lists Approve and Stop as actions of their own.

## Alternatives considered

- **Let the button approve**: one press would allow a command that the header does not show.
- **Show the next delivery step while the session runs or waits**: it invites committing half-done work. The menu still offers those steps.

## Consequences

- mod+g still stops a running session, as before, now without a button that says so.
- The phone is not affected. Its button never had these steps.

## Verification

A test of the header in each state, a test of the command center's rows, and the workspace header scenario, which presses mod+g over the Review pane and finds the request still waiting.
