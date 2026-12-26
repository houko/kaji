# Agent Note: Dispatched work outlives the daemon that places it

Status: implemented

## Problem

`kaji run --on auto --no-wait` could hang for minutes without a word, and vanish without an error when a rollout replaced the daemon while the work was queued. Nobody could tell a queue from a hang.

## Decision

- **The open request stays the queue, and the client carries it over.** Every run has an idempotency key; without one of the user's, the CLI makes one up. When the connection ends before the answer, the CLI waits up to two minutes for the daemon and sends the same request again. Only requests with the key are repeated, so nothing starts twice.
- **A host that restarts is asked again** in the same way (`callAcrossRelink`), as the receipt already says where the work went.
- **Placement says what it waits for.** `placement.update` tells the client which host clones the project, starts, or why none has room yet and for how long the work waits.
- **One clone for one task.** While the host that cloned the project is only short of room, no other host clones it too.

## Alternatives considered

- **A stored queue in the daemon**: work would survive even a client that goes away. It needs an owner for work whose client never comes back, and a second place to look for it. [An idle host takes placed work](2026-12-26-an-idle-host-takes-placed-work.md) rejected it for the same reason.
- **Hold back a rollout while work is queued**: nothing would have to be repeated. A busy fleet always has queued work, so updates would never arrive.

## Consequences

- If the CLI is stopped while the work is queued, the work is not placed. Its message names the key that continues the same run.
- A run that waits for its session to finish still ends when the daemon is replaced after the session started; the session goes on.

## Verification

`placement_restart_test.go` in `packages/daemon/server` replaces the daemon and the host in the middle, and `apps/cli/placement_test.go` replaces it under a running command.
