# Agent Note: A list of the user's own messages leads back through a conversation

Status: implemented

## Problem

A long conversation on a phone could only be scrolled. The desktop has ticks beside the text and keys that step from prompt to prompt, and find needs a word to look for.

## Decision

- Once the user has scrolled off the end, a round button stands over the one that leads to the latest message. It opens a sheet with what the user wrote, newest first, with its time, and the turn that is being read is marked. A press goes to that turn.
- The button is absent with fewer than two messages. What the daemon wrote in the user's name, the brief of an order, is not listed.
- The list holds the loaded part of the conversation. Its last row loads earlier messages while there are any.

## Alternatives considered

- A rail of marks at the edge that a finger slides along: its marks are far smaller than a finger, it shares the edge with the swipe back or the scroll bar, and assistive technology gets nothing from it.
- Buttons for the previous and the next message: getting five turns back takes five presses, and each lands at a place the user has to read first.

## Consequences

- The setting "Chat outline" stays the desktop's. The phone's button takes no room until it is of use.

## Verification

- `TestPhoneListsWhatTheUserWrote` in `apps/kaji/internal/ui/workspace`.
