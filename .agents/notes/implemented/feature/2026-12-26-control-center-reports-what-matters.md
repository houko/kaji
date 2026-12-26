# Agent Note: The control center reports transitions, and sessions nobody answers

Status: implemented

## Problem

The webhook of the [control center](2026-12-26-control-center.md) is read by whoever manages the work, often an agent that spends a turn on each delivery. A machine near a threshold sends `host.pressure` again and again, and an hourly digest repeats itself all night. At the same time a session that asks something is reported once: when that delivery is overlooked, it waits for hours and nothing says so. A merged pull request is not reported at all, and `idle` does not say whether the work is done.

## Decision

- **The center filters, the hosts do not.** A host sends every change over its link as before. The center keeps the raw state for `control status`, the page and the digest, and decides what goes to the webhook. The thresholds are therefore set in one place and work with hosts of any version.
- **`host.pressure` needs time in both directions.** It is sent once a host has been at `pressure_level` (severe) for `pressure_after` (5m), and once more when it has been below it for as long. A low disk is the exception: it does not pass by itself, so it is sent at once from the level warning on, and once more when it gets severe.
- **A state that is the same is not sent**, and neither is `session.failed` for a turn with `continues`, whose session goes on by itself.
- **`session.stuck` is sent once per request**, when it is `needs_input_after` (10m) old. The age counts from the oldest open request (`needsInputSince`, which the host reports), so another request in the same state starts anew. For a host too old to report it, it counts from when the center first heard of the wait.
- **`session.stuck` also covers sessions that get nowhere** without asking anybody, with the reason in `stuck`; see [the progress of sessions](2026-12-26-session-progress.md).
- **`session.stuck` has its own switch**, as the digest has. `control_center.events` cannot leave it out by accident, and a list written before the event existed gets it.
- **The digest is left out when it says nothing new**, unless a session waits for an answer or something happened to a pull request. While one waits, it goes out each time, with the ages. Load, ages and the wording of connection errors do not count as news. `digest_unchanged` sends it always.
- **`pr.merged` comes from the daemon of the session that opened the pull request**, on the change from another state to merged, and from the center's own [watch of the repositories](2026-12-26-pull-request-events.md), which adds the other pull request events. Whichever is first is sent, once per pull request. It is in the event webhook too.
- **A session with nothing left to do is `done`**, in events, status, digest and on the page. The center translated `idle` at first. Every daemon says `done` itself since [finished sessions leave the list](2026-12-26-finished-sessions-leave-the-list.md), because `idle` also covered sessions that wait for the user.

## Alternatives considered

- **Filter on each host**: less traffic on the links. The status would then lack the current load, every host would need the thresholds, and an older host would go on sending noise.
- **`session.stuck` in `control_center.events`**: one mechanism for all events. A list that names only `session.question` would then silently have no escalation, which is the failure this is meant to end.
- **Repeat `session.stuck` until someone answers**: cannot be overlooked. The digest already repeats every waiting session with its age, and a second repeating event is noise again.
- **Translate `idle` in the center only**: receivers of `event_webhook` and hosts of other versions keep their word. The same session then had two names, depending on where one looked.
- **Report every linked pull request that is merged**: also covers reviews. A session that lists the open pull requests of a repository links all of them.

## Consequences

- A receiver that compares `state` with `idle` has to compare with `done`. A host of an older version still says `idle` until it is updated, and its sessions are not reported as done. The event type `session.idle` keeps its name.
- A quiet night has no digest, so its absence no longer says that the center is down; `digest_unchanged` gives that back.
- What was sent is kept over a restart of the center ([delivery](../bug-fix/2026-12-26-webhook-events-survive-restarts.md)).
- `session.stuck` waits while its host is offline, which `host.offline` reports, and is up to 5 seconds late.
- A merge is seen when the pull request is next polled. One on another forge than GitHub that is merged after its session was archived is reported within 30 days of its first mention, for which the [task ledger](../architecture/2026-12-26-task-ledger.md) keeps it polled.
- A session that never had a message is `waiting_input`, not done.

## Verification

`control_filter_test.go` in `packages/daemon/server` moves the clock by hand and counts the events by sequence, so that silence is checked without waiting: jitter, sustained pressure and its end, unchanged states, escalation at the default and at a configured age, the next request, an offline host, a digest without news, and one event per merge.
