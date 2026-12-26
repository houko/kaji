# Agent Note: A parent hears from its children what it can still act on

Status: implemented

## Problem

A session that started others lives from the messages about them, and three of those went wrong. A permission request that the user had answered still woke the parent, which then learned that nothing was pending. A child whose turn an unexpected end of the daemon cut off never reported, so the parent waited, was then shown as finished, and the results of its gathered group stayed behind. A child whose parent was archived reported to nobody, not even the user.

## Decision

- The source of a permission notice carries `RequestID`. `clearPendingPermission` ends the request first and then takes the notice off every queue; `notifyFinishPermission` queues the notice first and then checks that the request is still pending. One of the two always takes it back. A notice whose text was edited loses the ID and stays. A daemon that starts drops all queued permission notices, because a turn that goes on asks again.
- `reportCutChildren` runs at the end of `ResumeRecoveredSessions` and ends the subscriptions of cut children as errored. It recognizes them by the `daemon_exit` row at the end of the transcript, which is [written only for turns that nothing continues](../feature/2026-12-25-cut-turns-end-with-a-line.md).
- A child whose worker outlived the daemon without the turn is reported once the worker's past events are applied (`reattached`), since they can still start another turn.
- The worker of a swarm is left to `restoreWorker`, which lets it go on or, when its retries are used up, reports it.
- A parent whose own turn was cut by the same end is not started. The messages wait in its queue.
- `raisesAttention` looks at the direct parent only. When that one is gone, archived or closed, the child asks the user itself.

## Alternatives considered

- **Check the request when the notice is taken off the queue**: a single place. The queue is taken from in five places, the user would go on seeing a notice that means nothing, and it would still be there for them to answer.
- **Remember the cut turns in memory only**: no read of the transcript. A daemon that cannot open its port settles the turns and goes away, and the next one would not know about them.
- **Drop the messages to a parent that was cut too**: its queue stays empty. When the user lets it go on, it would wait for children that are done.
- **Follow the chain of parents up to a live one**: a live grandparent did not ask about this child, so no message about it reaches the grandparent.

## Consequences

- After a crash every parent that waited gets one turn about what was cut, and the user sees the cut parents with a queued message.
- A child that has more queued messages is reported as interrupted too, since nothing starts that queue.
- A session that is started in some other way after a crash must not get a `daemon_exit` row, or its parent is told that it was interrupted.
- A request that was pending when its parent was archived is not announced again.

## Verification

`parents_hear_test.go` answers requests before and after their notice, edits a notice, starts a second manager on the store of a running one, and archives, closes and deletes parents.
