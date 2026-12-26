# Agent Note: Webhook events survive restarts and an absent receiver

Status: implemented

## Problem

A manager that relies on the webhook of the [control center](../feature/2026-12-26-control-center.md) does not poll, so an event that is lost is never heard of. The deliveries themselves worked, and a changed config applied at once, but events got lost in between:

- A rollout restarts the center with every merge. It then took over the state of its hosts silently, so a session that ended meanwhile was not reported.
- Events that were not delivered within two seconds of the stop were dropped.
- A receiver that was away was tried five times in about ten seconds.
- A session that stopped at a limit, or whose turn was cut off, is `waiting_input` since [finished sessions leave the list](../feature/2026-12-26-finished-sessions-leave-the-list.md), which no event of the default ones reported.
- Nothing told of the end of a rollout, and there was no way to check the receiver but to wait for something to happen.

## Decision

- **The center writes down what it knows of its hosts** (`control-center.json`, `control_state.go`): the position in each host's event log, the states of the sessions, and what was reported already. It is written every 5 seconds when it changed and at the stop. The existing answer to a watch then gives the missed events, or the difference when the host restarted too.
- **Its own sessions are compared 15 seconds after the start.** Until a session is taken up again, it can look as if it had ended. One that changed since the start has reported that itself and is left out.
- **`session.question` also reports `waiting_input`**, once a session that was in another state has been in it for 15 seconds. A new session without a message is not one. The delay is for sessions that their daemon is still taking up again.
- **State older than three days is not used**, as for pull requests: nobody wants a flood of old events.
- **Undelivered events are in a file** (`control-webhook-queue.json`, `event-webhook-queue.json`), written once a delivery failed and at the stop. A delivery that works costs no write.
- **A receiver that does not answer is not one that refuses.** Without an answer an event is tried for a day, with at most about 15 seconds between two attempts. An answer of 408, 429 or 5xx is tried five times, so that one event the receiver cannot take does not hold up the others for long.
- **Delivery is at least once.** `X-Webhook-Id` and `X-Webhook-Event` repeat the `id` and the `type` of the body. They are what the generic HMAC preset of Kaji's own webhooks reads, so a receiver can drop a repeated event before it parses it.
- **`rollout.done` and `rollout.failed` come from the state file of `kaji rollout`.** The daemon looks at it every 2 seconds. A rollout is known by its commit, its start and how it ended, so the regular check of the nodes afterwards is no second event.
- **`kaji control test` posts past the queue** and returns the status of the answer. It ignores `control_center.events`, and says so when they leave the type out. The sample has `test: true`.
- **`kaji control status` shows the delivery**: the last one, how many events wait, and the last error.

## Alternatives considered

- **`kaji rollout` calls the daemon when it ends**: no file to look at. The rollout replaces that daemon on the way, so the call can meet none, and would need a queue of its own.
- **Write every event to disk before it is sent**: loses nothing in a crash either. It costs two synced writes for each event, and after a crash the comparison of the states finds most of it.
- **Send the secret itself in a header**: easier to check. It would be in the log of every proxy on the way, while the signature is worth nothing for another body.
- **Give each event its own retries, in parallel**: an event the receiver cannot take would hold up nothing. The order would be lost, and `session.idle` could arrive before the question that preceded it.
- **GitHub webhooks for the pull requests**: rejected in [pull request events](../feature/2026-12-26-pull-request-events.md).

## Consequences

- A receiver can get an event twice, with the same `id`, after a crash or when its answer was lost.
- Events that wait over a restart get new numbers in `sequence`, which starts at 1 again.
- The queue holds 1024 events; further ones are dropped with a warning in the log.
- `control_center.events` that lists events does not get the new ones until they are added.
- A rollout whose directory was moved with `--dir` is not reported.

## Verification

`sender_test.go` in `packages/daemon/eventhooks` has a receiver that comes back only after a restart. `control_push_test.go` in `packages/daemon/server` ends a session on a host while the center is down, and covers the center's own sessions, the disk, rollouts that replace the daemon, a read at the end of a turn and a sample of each type. `conflict_test.go` in `packages/daemon/repowatch` covers conflicts.
