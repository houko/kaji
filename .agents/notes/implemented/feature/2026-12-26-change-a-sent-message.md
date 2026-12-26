# Agent Note: A sent message can be changed or sent again

Status: implemented

## Problem

A typo in a prompt, or an answer that missed the point, needs the prompt to go out again without what followed. The menu of a sent message had one entry, the prompt link. The way back was the rewind dialog from a reply or for the last prompt, whose text came back only into an empty composer and without its files.

## Decision

A message the user sent has four actions, in its menu and in the line of its portrait while the pointer is on it, next to the time it was sent: copy, edit and send again, send again, and copy prompt link.

- **An edit lives in the composer** (`state.MessageEdit`, one per session). Its text and files replace the draft, which waits in the edit and comes back as the edit is sent or left. Nothing leaves the conversation before the user sends. Edits are stored on the device (`kaji.messageEdits`), as the waiting draft would be lost otherwise.
- **Sending** (`AppState.resend`) rewinds the conversation to before the message and then sends the new one. Files are not touched: the rewind dialog stays the way to take them back. The strip over the composer says both.
- **A question first** when a running turn would stop, and for "Send again" also when later prompts would leave the conversation. An edit has said so already.
- **Nothing is lost**: a rewind that is refused opens the edit again with its text. A message that is refused after the rewind waits in the composer ahead of the draft, and one cut off by the connection waits in the outbox.
- **Not possible** while other messages wait for the session, since the daemon starts them as the rewind ends, ahead of the new one. A message that another device has taken out of the conversation leaves the edit, and its text goes out as a new one.

The main chat and the split have the actions, as they have a composer. Other views of a conversation keep copy and the prompt link.

## Alternatives considered

- **Rewind as the edit starts**: the composer would need no state of its own. Leaving the edit could not bring the conversation back.
- **A request that rewinds and sends in one step**: the daemon could put the message ahead of waiting ones and no answer could be lost between the two. Older daemons would refuse it, and both steps have to exist for them.
- **Change the message where it stands**: the text is edited in its place. It needs a second editor with files, mentions and drafts.

## Consequences

- If the app closes between the rewind and the send, the conversation has gone back and the new text is gone. The time in between is that of one answer.
- Phones keep their own menu of a message, which has no edit yet.

## Verification

`resend_test.go` in `internal/state` covers the order of the two requests, the draft that comes back, both failures, the questions, waiting messages and a message that is gone. `TestKajiMessageActions` runs it in the app against a daemon.
