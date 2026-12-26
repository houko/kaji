# Agent Note: A catch-up names the rows that were taken back

Status: implemented

## Problem

A message sent into a running turn that the agent did not read leaves the timeline and is queued again. The event that says so reaches only the apps that are connected. One that was away caught up by sequence, saw nothing new about that row and kept it as delivered, beside the prompt it had become. After a restart of the daemon, a message from another agent also lost its sender on that way back.

## Decision

- **`RetiredSequences`** in `FetchTimelineResponse` lists every row retired in the current epoch, wherever the cursor is, and the app drops those it holds. A rewind starts a new epoch, so its rows are not in the list.
- **Freshness**: a session with such rows is never reported as current, because only a page can tell an app about them.
- **Sender after a restart**: `openSteering` rebuilds steers of other sessions from their rows as well. The row may hold a shortened body, so the text comes from the message itself, which its ID identifies.

## Alternatives considered

- **Give a retired row a new sequence**: the usual catch-up would then carry it. The cursor and the order of the conversation both rest on a sequence that never changes.
- **Record when each row was retired**: the list would be shorter. It needs a new column, while few messages per session are ever taken back.

## Consequences

- A session with a retired row costs one page request at each reconnect.
- The field is optional. An older app ignores it and an older daemon does not send it, and then the message still shows twice.

## Verification

`steer_test.go` in `packages/daemon/session` covers the page, the freshness and the sender, and `timeline_retired_test.go` in `apps/kaji/internal/state` the app.
