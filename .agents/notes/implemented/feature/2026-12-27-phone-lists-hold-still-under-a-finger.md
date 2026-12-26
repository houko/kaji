# Agent Note: Phone lists hold still under a finger

Status: implemented

## Problem

Control and Spaces sort themselves by what needs the user and by what changed last, so a row could move just as a thumb came down on it. Control kept its order while a finger was down, and ignored a tap on a row that had just moved, but let go 120 ms after a scroll and did not know that the list still glided. Spaces kept its order for a mouse and for the keyboard, not for a finger.

## Decision

- `phone.ListHold` says when the user has a hand on a list: from the first touch until the finger is up and the list has come to rest. It lets go 120 ms after a tap, whose press is still on its way, and 800 ms after a scroll, since the reader has just found the row and is about to tap it.
- Control and Spaces both keep their order meanwhile and take in the changes at once afterwards. What a row says stays current.
- Spaces uses the freeze the sidebar has for the pointer, with a reason of its own. A screen reader is not told how many rows a touch held back.

## Alternatives considered

- Sorting only when the page opens: a request that needs an answer would stay far down in a list that is open for hours.
- Ignoring taps on rows that moved, alone: the reader taps, nothing happens, and has to find the row again.

## Consequences

- Team needs none of this: it lists departments by floor and people by desk, and bots by when they were made.

## Verification

- `TestControlHoldsItsOrderUnderAFinger` and `TestControlHoldsItsOrderJustAfterAScroll` in `apps/kaji/internal/ui/screens`, `TestPhoneSpacesHoldStillUnderAFinger` in `apps/kaji/internal/ui/sidebar`.
