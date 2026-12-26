# Agent Note: What is typed without a field goes to the composer

Status: implemented

## Problem

After a click on the transcript, or on the way back from another pane, no field had the keyboard. What the user typed then was lost until they clicked the message box.

## Decision

The composer asks for the keys that nothing else takes, with NSGo's `Scope.FocusOnTyping`: the first character gives it the keyboard and is part of the message. On Home the field of the new task does the same.

- **Whichever pane is open beside the chat**: the single-key shortcuts, such as j and k in Review, work only while their pane has the keyboard, and then nothing goes to the composer. A terminal keeps the keyboard in the same way.
- **With two chats beside each other**, the one that was written in last gets the text.

## Alternatives considered

- **Focusing the composer whenever nothing has the keyboard**: it takes the keys of a transcript that is being read, such as Space and the arrows, and opens the on-screen keyboard on a tablet.

## Consequences

- A letter pressed while nothing has the keyboard is no longer without effect beside a chat, so a new single-key shortcut has to be bound in the scope that takes it.

## Verification

`TestKajiTypingGoesToTheComposer` types beside a chat and on Home without choosing a field first, and in a terminal that has the keyboard.
