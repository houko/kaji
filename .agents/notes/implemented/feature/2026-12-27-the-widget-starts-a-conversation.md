# Agent Note: The widget starts a conversation

Status: implemented

## Problem

The Home Screen widget lists the sessions that run. While none runs, which is when someone would start one, it said so and a tap only opened the app.

## Decision

- The last line of a medium widget, and of either size while nothing runs, says "New conversation" and opens `kaji://compose`, the link of the app icon's menu.
- A small widget has one link for all of it. It opens the session it shows, and a new conversation while there is none.

## Alternatives considered

- A second widget of buttons alone: it takes a place on the Home Screen for what the app icon's menu does with a long press.
- A button that dictates: only iOS recognizes speech for the app, and the app icon's menu has it there.

## Consequences

- A widget keeps what the app wrote last, so the line appears once an updated app has run.

## Verification

- `TestLiveActivityFollowsSettings` finds the link in a medium widget and the session's in the entry.
