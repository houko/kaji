# Agent Note: Phones show what a session says about itself

Status: implemented

## Problem

The desktop conversation gained a recap of where the work stands, a card for a rule the session proposes, a translated notice when a turn is tried again or another model takes over, and an "Always allow" for one command. The phone has its own transcript and cards, so it showed none of these. The notices appeared as the English text that the daemon writes for clients that do not know them. "Always allow" on a phone could only cover the whole tool, which is more than most people want to grant from a small screen.

## Decision

- **Recap**: a quiet line at the end of the transcript, before the cards that ask for something. It scrolls with the conversation, so it takes no room from the composer.
- **Rule proposal**: a card like the phone's other cards at rest, with "Decline" and "Review". Review opens the rule sheet the phone already has. `ruleProposal` and `ruleProposalReview` are shared with the desktop card.
- **Retry and backup model**: transcript notes in the app's language, with the agent's own error below.
- **Always allow**: when the request says what its command does, the first button names the command and the second one the tool. Each asks again before it grants and says in the question what it covers. The deck on the home page still offers neither.

## Alternatives considered

- **The recap above the composer, as on the desktop**: with the keyboard open it would take two or three lines from the few that remain.
- **One button that opens a choice between command and tool**: one row less, but a third tap, and the narrow choice would no longer be the one at hand.

## Consequences

- The request card on a phone is one row taller when both are offered.
- `modelHandoverText`, `turnRetryText` and `currentRecap` serve both layouts, so a change of wording reaches both.

## Verification

`TestPhoneSessionNotes` shows the notices, the recap and the rule card in English, Japanese and Chinese on a 320 point wide screen with large text, and opens the review. `TestRequestCardAlwaysNamesTheCommand` covers which buttons a request gets and that each asks again.
