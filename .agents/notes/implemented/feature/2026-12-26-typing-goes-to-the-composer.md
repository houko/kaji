# Agent Note: What is typed without a field goes to the composer

Status: implemented

## Problem

After a click on the transcript, or on the way back from another pane, no field had the keyboard. What the user typed then was lost until they clicked the message box.

## Decision

The composer asks for the keys that nothing else takes, with NSGo's `Scope.FocusOnTyping`: the first character gives it the keyboard and is part of the message. On Home the field of the new task does the same.

- **Only while the chat is in front**: the composer stays under every pane, and the others have keys of their own, such as j and k in Review.
- **With two chats beside each other**, the one that was written in last gets the text.

## Alternatives considered

- **Focusing the composer whenever nothing has the keyboard**: it takes the keys of a transcript that is being read, such as Space and the arrows, and opens the on-screen keyboard on a tablet.

## Consequences

- A key without a field no longer does nothing while a chat is in front, so a new single-key shortcut there has to take its key before the composer does.

## Verification

`TestKajiTypingGoesToTheComposer` types in the chat, beside a file and on Home without choosing a field first.
