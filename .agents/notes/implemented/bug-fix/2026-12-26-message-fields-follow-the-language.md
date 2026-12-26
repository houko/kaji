# Agent Note: Message fields follow a change of the language

Status: implemented

## Problem

After a change of the app's language, message fields kept the old one in their name and in the texts of Send and Stop. The quick task panel showed it most: its window is built once and only hidden, so it kept the language of the start until the app was closed.

## Decision

Every message field gives NSGo's composer functions for its texts (`LabelFunc`, `SendLabelFunc`, `StopLabelFunc`), as it already did for the placeholder. This holds for the chat, the second conversation beside it, side chats, Home and the quick task panel.

The composer read those texts once, so the functions were added to NSGo first (nsgo-dev/nsgo#6240).

## Alternatives considered

- **Build the fields again when the language changes**: the field would lose its caret, its selection and an unfinished input method composition.
- **Build the quick task panel each time it shows**: it opens by a key and has to be there at once.

## Consequences

A new message field has to pass functions as well. The composer still takes plain strings, which keep the language in which they were read.

## Verification

`TestKajiQuickTask` changes the language to Japanese and back and finds the panel's button in each.
