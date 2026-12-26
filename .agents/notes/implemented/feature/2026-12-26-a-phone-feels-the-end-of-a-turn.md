# Agent Note: A phone feels the end of a turn

Status: implemented

## Problem

A notice tells of a turn that ends elsewhere, but not of the one on screen. Somebody who waits in a conversation with the phone in the hand and the eyes on something else had to keep looking.

## Decision

- As a turn ends in the conversation on screen, a phone or tablet plays the system's haptic for success, and the one for an error when the turn failed.
- Nothing is felt for a turn the user stopped, for one of another session, with a page over the conversation, or while the app is not in front. Those have a notice or an answer of their own.
- There is no switch in Kaji: the system's own setting for haptics counts.

## Alternatives considered

- A light tick for every tool call, as some chat apps do for every word: work of an agent has hundreds of them.

## Consequences

- A turn that ends and is followed at once by a queued message is felt too, since its answer is there to read.

## Verification

- `TestTurnHaptic` in `apps/kaji/internal/state`. The haptic itself was not felt on a device.
