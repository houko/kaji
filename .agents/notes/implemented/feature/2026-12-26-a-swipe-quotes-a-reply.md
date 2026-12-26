# Agent Note: A swipe quotes a reply

Status: implemented

## Problem

Answering one of several replies on a phone took a long press, "Select text", a selection and "Quote". Messengers have taught everybody to pull a message aside for that.

## Decision

- Pulling a reply to the left by 64 points quotes the whole reply in the next message and opens the keyboard. The mark beside it fills and the phone ticks once letting go would quote, so a pull can be taken back.
- The long press offers "Quote" too, which assistive technology gets by name, as the other actions of a message.
- The reply follows the finger only after 20 points sideways. A wide code block or table scrolls after 10 and so keeps its own touch, and 12 points up or down leave the touch to the transcript. The swipe back starts at the edge of the screen and is not affected.
- What is quoted is what shows: the translation while the reply shows it. A reply that is still written cannot be quoted.

## Alternatives considered

- `base.SwipeActions`, as in the lists: it reveals a button that waits for a press, which is one step more, and its row stays open.
- The user's own messages: a quote names a response, and the host tells the session so.

## Consequences

- A quote longer than `protocol.ResponseQuoteMaxChars` is cut with the notice a selection gets.

## Verification

- `TestPhoneSwipeQuotesAReply` in `apps/kaji/internal/ui/workspace`.
