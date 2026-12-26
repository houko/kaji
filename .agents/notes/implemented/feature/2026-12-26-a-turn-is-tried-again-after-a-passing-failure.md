# Agent Note: A turn is tried again after a passing failure

Status: implemented

## Problem

Agents repeat a failed model request for a minute or so and then give up. An overloaded service or a lost connection then ends the turn, blocks its goal and leaves the queue waiting, so one short outage ends an unattended night. Claude Code even reports it like a reply, with `is_error` on the result: the turn looked finished, and a goal started its next turn into the same outage.

## Decision

`runProviderTurn` in `packages/daemon/session/turn_retry.go` runs the provider's turn again after a passing failure: up to `turn_retries` times in a row (5 by default, 0 for off), after 15 s, 30 s, 1, 2 and then 4 minutes.

- **The retry is part of the turn.** The session stays running, so its goal, queue, schedule, parent session, webhooks and attention need no rule of their own, Stop ends the wait like any turn, and older clients show a working session. The wait shows as the activity "waiting" and does not count as a stall. It does count toward a turn's time limit.
- **What passes is an allow list** (`IsPassingError`): 408, 429, 500, 502 to 504 and 520 to 529, and texts of an overloaded service, a broken connection or a missing network. A status decides over the wording. A refused connection is not on the list, since that is a proxy that does not run or a wrong address.
- **Usage limits keep their own continuation at the reset.** Only a rate limit that names neither a reset nor an account limit is tried again.
- **A try that said or did something is continued, not repeated**: the next prompt asks the agent to go on in the same conversation. A try that did nothing gets the same prompt again. Without a conversation to resume, a try that did something is not repeated.
- **A finished tool call starts the count again**, since the outage was over in between. Four times `turn_retries` tries is the most for one turn.
- **Claude's failed result becomes the turn's error**, and is no longer shown as a reply. That holds for every failed request, such as a refused login, an unknown model or used-up credit, so a goal stops there instead of starting its next turn into the same error; only the passing ones are tried again.
- **The worker lets go of the failed try before the wait**, so the same turn ID can run again. After a daemon restart the worker replays only the last try, whose events may use only the rows after the last retry (`rowsOfLastTry`). A daemon that ends during the wait marks the session to continue at the next start, as for any turn it ends.

## Alternatives considered

- **Settle the turn and continue it later, like a usage limit**: a state the session, goals, queue, schedules, webhooks, the inbox and every client would have to know. It suits waits of hours, not of seconds.
- **Retry in each provider**: they would each need the waiting, the notice and the restart rules, and the agents already do their own short retries there.
- **Retry every error**: a refused login or an unknown model would keep the person waiting for minutes for an error that was certain at once.

## Consequences

- An outage that outlasts the tries fails the turn about eight minutes later than before, plus the time the agent spends on its own retries.
- A turn taken over after a daemon restart, a turn the agent started by itself and a compaction are not tried again.
- The token counts of a turn include its failed tries.
- An agent that names none of the listed failures in its error is not recognised.

## Verification

`TestIsPassingError` holds texts recorded from Claude Code and Codex against a local server that refused every request. `TestTurnIsTriedAgainAfterPassingErrors`, `TestTurnIsNotTriedAgain` and `TestWaitingToRetryKeepsTheSessionRunning` cover the prompts, the rows, the limits and Stop, `TestClaudeFailedRequestFailsTheTurn` Claude's result, and `TestRetriedTurnGoesOnAcrossARestart` and `TestSessionWaitingToRetryContinuesAfterARestart` real workers. `TestKajiTurnRetry` shows the wait in the app.
