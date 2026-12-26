# Agent Note: A group reply belongs to the message that asked for it

Status: implemented

## Problem

A bot answers a group from a session of its own, and the service posts the reply to the group when the turn ends. It looked for the reply by row number: it noted the newest row when it sent the prompt and took the text after it when a turn ended. The timeline is read from its oldest row, so the noted number was that of the first row. A turn that ended without text posted the reply of an earlier one again, and a session with more than 200 rows never posted a reply again.

There was one tracker for each session. A second message that arrived while the bot was still writing replaced it, so the first reply was lost or was posted as the answer to the second message. The trackers lived in memory only, so the reply of a turn that outlived a daemon restart was never posted.

Waking bots also saved the copy of the group it had read before. That undid a rename or a member change made meanwhile, forgot sessions that another message had started, and brought a deleted group back.

## Decision

- **The prompt's row carries the ID of the group message.** The service sends the prompt with the message's ID as the client message ID, which the session keeps through its queue. When a turn ends, the rows of that turn name the message that it answers and hold the reply. A turn in the session that no group message asked for posts nothing.
- **A session has as many trackers as it has prompts waiting**, in the order they were sent. A turn that goes on without a prompt of its own, for a goal or on a backup model, belongs to the prompt it continues.
- **A turn is answered once, however often its end is reported.** The end of a turn is reported again when the session compacted itself after it and nothing else followed. The tracker keeps the ID of the turn that ended last and whether that end was answered, so the second report only ends the tracker, or tells the group of a failure when nothing was posted before. The result of a delegated item is likewise read from before the compaction.
- **After a restart the tracker is made again from the stored message.** That happens only when the bot has not answered the message yet and the group was not stopped since.
- **A session is created and recorded before its first prompt is sent**, and the bots of one group are woken for one message at a time.
- **The daemon alone says which sessions belong to a group.** `UpdateBotGroup` changes the stored record under the store's lock. The sessions in a group that a client sends are ignored, because the app sends the group as it last saw it.

## Alternatives considered

- **Read the newest rows and keep the row numbers**: the smallest change. It does not say which of two waiting messages a turn answers, and nothing of it is left after a restart.
- **Store the trackers**: it needs a table and clean-up for what the message ID in the timeline already says.
- **Refuse a message while the bot replies**: people write several messages in a row.

## Consequences

- A turn that was compacted because its context was full sends its prompt again under a new ID. The service recognizes it by its text, which it does not know after a restart; such a reply is then not posted.
- After a restart it is not known whether the bot had been free to pass, so a reply of only `[PASS]` is not posted.

## Verification

`bots/group_turns_test.go` runs groups on a real session manager: a long history, a turn without text, a second message during a reply, a restart during a turn, a turn that is reported twice, a rename and a deletion while a bot is woken, and concurrent messages.
