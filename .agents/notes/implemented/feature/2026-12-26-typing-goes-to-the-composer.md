# Agent Note: What is typed without a field goes to the composer

Status: implemented

## Problem

After a click on the transcript, or on the way back from another pane, no field had the keyboard. What the user typed then was lost until they clicked the message box.

## Decision

The composer asks for the keys that nothing else takes, with NSGo's `Scope.FocusOnTyping`: the first character gives it the keyboard and is part of the message. On Home the field of the new task does the same.

- **Beside any pane but Review**: its keys j, k, n and p work while nothing has the keyboard, so a message typed there would lose those letters. A terminal has the keyboard itself.
- **With two chats beside each other**, the one that was written in last gets the text.

## Alternatives considered

- **Focusing the composer whenever nothing has the keyboard**: it takes the keys of a transcript that is being read, such as Space and the arrows, and opens the on-screen keyboard on a tablet.

## Consequences

- A letter pressed while nothing has the keyboard is no longer without effect beside a chat, so a new single-key shortcut there takes that letter out of what is typed, as in Review.

## Verification

`TestKajiTypingGoesToTheComposer` types beside a chat and on Home without choosing a field first, and beside Review and in a terminal, where nothing goes to the composer.
