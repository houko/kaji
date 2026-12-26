# Agent Note: Notices that wait together go out as one message

Status: implemented

## Problem

A session that works while its children end finds one notice for each of them in its queue. Every notice started a turn of its own, so five ends cost five turns, and a message the user had sent after them waited for all five.

## Decision

`takeQueuedLocked` (`packages/daemon/session/queue_edit.go`) is the only way to take the next message off a queue. When the head is a notice about another session, it takes the notices right behind it too and joins them.

- Only neighbors are joined. A message of the user, of another session or about a lock, and a compaction, ends the run and keeps its place.
- The joined message carries the event that needs a look most, in the order errored, permission required, closed, finished, and names only the sessions with that event. The text holds all notices in their order.
- More than a dozen notices share the length of a dozen, as the reports of a gathered group do.
- In the queue the notices stay apart until then. When a cost cap or budget holds the turn after all, `finishTurn` puts the original queue back.

## Alternatives considered

- **Join a notice to the last one as it is queued**: the queue shows one line. A notice could no longer be withdrawn when [its request is answered](../bug-fix/2026-12-26-parents-hear-from-their-children.md) or the parent waits for that end itself, and a user could not remove a single one.
- **Collect all notices of the queue, also those behind other messages**: saves more turns. A notice may be the answer to what an earlier message asks for, so changing the order changes what the session understands.
- **Name all sessions of the joined message in the row**: complete. "Alpha, Beta stopped with an error" is wrong when only Beta failed.

## Consequences

- A code path that takes a message off the queue in another way brings back a turn for each notice.
- "Send now" on a notice sends the notices at the head of the queue with it.
- The joined message has no turn or request ID, so nothing withdraws it once it was taken.

## Verification

`notice_merge_test.go` queues notices with messages of the user and of a lock between them, behind a cost cap, across a restart, and forty at once.
