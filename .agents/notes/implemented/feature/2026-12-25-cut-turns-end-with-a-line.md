# Agent Note: A turn that was cut short ends with a line that says so

Status: implemented

## Problem

A turn that someone stopped left its running commands marked as running. A turn that the daemon's own end cut off left them running for good, with a question that still waited, and nothing in the transcript said what had happened. Other sessions that waited for it were not told.

## Decision

Both turns settle their open rows and close with a row of the type `turn_interrupted` (`packages/daemon/session/turn_end.go`). `Interrupted` holds the reason, `stopped` or `daemon_exit`, and `TurnDurationMs` how long the turn had run.

- `settleOpenRows` marks unfinished tool calls as canceled and ends streaming rows. A stalled turn is settled the same way and closes with its error as before.
- `settleCutTurn` runs when a daemon starts, for a turn that was active and that no worker goes on with. The session then asks for attention.
- A turn that goes on by itself gets no line: one whose worker outlives the daemon, a session that is resumed on startup, a queued message that is sent now, and a steering interruption.
- `Text` and the session's `LastError` carry the English sentence. Clients recognize `TurnCutByExitText` and say it in the user's language.

## Alternatives considered

- **An error row**: every client already draws one, also older ones. A stop by the user is not an error, and the row would count as a failure in the summaries of the session.
- **Let the client infer it from the session's status**: nothing would be stored. The status only tells about the last turn, so an older turn in the transcript would still end without a word.

## Consequences

- Nothing in a finished transcript reads as running.
- Older apps show the English text of the row.
- After a crash the duration is that of the last row that was written, so the line for `daemon_exit` leaves it out.
- A new way for a turn to go on by itself must keep clear of `recordStopped` and `settleCutTurn`, or the transcript says that it ended.

## Verification

`turn_end_test.go` stops a turn and cuts one off, and checks the rows, the question and the waiting sessions. `TestKajiTurnEnds` shows the lines on the desktop and the phone.
