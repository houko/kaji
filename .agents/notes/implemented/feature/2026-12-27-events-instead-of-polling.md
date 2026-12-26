# Agent Note: Everything a manager would poll for is an event

Status: implemented

## Problem

A manager agent behind the [control center](2026-12-26-control-center.md) heard of sessions that ended or asked, of pull requests and of [rollouts](2026-12-27-rollout-events.md). For everything else it asked again and again: whether a swarm still ran, whether work had found a host, whether a cloud node had come up and what it cost, whether an agent on a host was still signed in. Each look costs a turn of the model, and most of them find nothing new.

## Decision

**Each of these changes is an event with a type, a payload of its own and a `summary`**, one plain sentence that `HookEvent.Describe` in `packages/protocol/fleet_events.go` makes. README has the list. Both webhooks can send all of them, and the center does so by default, apart from `session.state` and `session.finished`, which repeat others.

**An event that existed keeps its name.** Two names for one fact would make each receiver handle both:

| Asked for | Name |
| --- | --- |
| session done, needs input | `session.idle`, `session.question` |
| host changed its version, daemon updated itself | `rollout.host_rolled` |
| update did not start or was rolled back | `rollout.host_failed` |
| budget threshold crossed | `cloud.budget`, which `cloud_pool.daily_alert_usd` sends too |
| merge conflict detected, checks passed | `pr.conflict`, `pr.checks_passed` |
| approval, input, credentials or a decision needed, and past its limit | `session.question` with `needs`, then `session.stuck` with `no_answer` |
| no progress | `session.stuck` with `no_progress` |
| disk low, sustained severe pressure | `host.pressure`, already held back until it lasts |

**The host reports what only it can see, and the center derives the rest.** `session.created`, `session.phase` and `session.archived` follow from the state that the center keeps, so it makes them itself. That works for hosts with an older Kaji, and for what changed while the link was down. It ignores these types from a link, or they would come twice.

**A prompt that a restart cut off is a state and an event.** The turn ended with the old daemon, so nobody was there to report it. The new daemon knows the cut turns that it does not continue. It sends `session.prompt_cut` to its own webhook and keeps the cut in the state of the session (`ControlSession.Cut`) until the next turn. A center that was linked before finds it there when it compares the state after the restart, and reports each cut once by its time. While that type is wanted, the center leaves `session.failed` and `session.question` out for the same stop.

**State that has no event inside the daemon is compared every 30 seconds on the host** (`packages/daemon/server/host_events.go`): agents, `config.yaml`, budgets, ends of sign-ins. All of it is in memory or on the local disk. What was reported is kept in `host-events.json`, so that a restart repeats nothing and does not hide a change.

**Jitter is held back where the event is made:**

- An agent has to stay lost or ready for a minute. The first look after the first start is the baseline.
- `session.progress` goes to the center's webhook at most every 5 minutes for each session. The newest report in between is sent afterwards, unless the session has ended. A change of phase is sent at once.
- `placement.queued` is sent once for each request, and for a swarm once for each reason. The reasons change with the load of the hosts all the time.
- Budgets have three steps, each once a day. A failed update is reported once for each version, and a failed destruction once it has failed three times.
- A session that waits for nothing but permissions sends `session.permission_requested` and no `session.question` beside it.

**One query has the state behind the events.** The digest and the status have `details` for each host, which the center reads from the hosts at that moment through `control.host.request`, with a limit of 5 seconds. A manager needs it at its start and after a gap in `sequence`.

**Errors in events are redacted and cut**, since they leave the computer.

## Alternatives considered

- **Rename to the words of the request**, such as `session.done`: easier to guess. It breaks receivers that are in use, for no new fact.
- **The hosts send `details` with each change, and the center keeps them**: the query would need no other computer. Costs of nodes and budgets of swarms change every second, so the copy would be old or cause constant traffic.
- **The center watches the agents and budgets of the hosts**: one place to look. It polls over the network what the host has in memory, and is blind while the link is down.
- **An event for each change of a reason to wait**: more complete. With a few busy hosts it is several a minute, which is the noise that this change is to remove. The queue in `details` has the current reasons.
- **Send only new types by default that need an action**: fewer turns for the manager. It would then ask for the others. `control_center.events` narrows the list for whoever wants less.

## Consequences

- A manager that lists `control_center.events` gets none of the new types until it adds them.
- The default stream has more events than before. A receiver that starts a model for each should group them.
- Hosts need this version for swarms, placement, cloud, agents, updates, config and sign-ins. An older one has no `details`.
- Only the end of a GitHub token that `gh` holds is known in advance, and only when it has one. Whether an agent's own sign-in ends soon is not known; it is reported as `host.provider_lost` when the agent says so.
- The digest key ignores `details`: a change there is an event already and is no reason for a digest.

## Verification

`host_events_test.go` in `packages/daemon/server` runs each check with a clock of its own, a placement between two daemons, the life of a session heard and missed, and the details of an online and an offline host. `prompt_cut_test.go` starts a daemon on the record of a killed one and compares restarts of a host and of the center itself. `TestControlWebhookTest` sends a sample of each type and checks payload and summary. `TestNodeEvents` in `packages/daemon/cloud`, `TestUpdaterSaysWhatItDoes` in `packages/daemon/cluster` and `TestSwarmEndsWhenItsTimeIsOver` in `packages/daemon/session` cover the sources.
