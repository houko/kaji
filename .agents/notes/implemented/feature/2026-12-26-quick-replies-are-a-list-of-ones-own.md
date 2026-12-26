# Agent Note: Quick replies are a list of one's own

Status: implemented

## Problem

The message box offers six short replies, such as "Continue" and "Commit and push": in a row above the keyboard on a phone and in the menu beside Send on a computer. They were fixed. Everyone repeats other phrases, and a phone is where typing them costs the most.

## Decision

- **The host keeps the list** (`quick_replies` in its config), so one written on the computer is there on the phone. A host without one offers the built-in six in the language of the app.
- **Settings > Prompts edits it as a text with one reply on each line.** Order, removal and addition need no controls of their own. An empty text brings the built-in ones back, and saving exactly those keeps the host without a list, so they still follow the language.
- **The menu beside Send leads there**, and so does a pencil after the last reply in the row of a phone.
- `AppState.QuickReplies` and `AppState.SetQuickReplies` are the one way to read and write the list, for the phone too.

## Alternatives considered

- **A list on each device**: it would have to be typed again on the phone, which is the device it is for.
- **Saved prompts**: they have names, fields and settings and open a form. A reply is a few words that go into the box as they are.

## Consequences

- An app connected to several hosts shows the list of the active one.
- A daemon that does not keep the list yet says so by the missing `quickReplies` feature, and the app then hides the editor.
- An older app that saves the host's config leaves the list as it is.
