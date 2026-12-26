# Agent Note: Swarm tasks are placed, retried and cleaned up like work in a cluster

Status: implemented

## Problem

A swarm asked one question about a host: is it under the load cap? The lead could name a host but not say what kind it needs, a large build counted like a small edit, and an urgent task waited behind the rest. A worker that failed on a passing error ended its task. A task that waited did not say why, nothing kept a record of what happened, and the worktrees of finished workers stayed until someone removed them.

Kubernetes has an answer to each of these. The work was to find which of its ideas fill a gap here and which repeat something Kaji has.

## Decision

The stored queue of a swarm is the desired state, and the scheduler's rounds bring the workers in line with it. The additions keep to that and bring no second controller.

- **Labels and taints belong to a host's own placement settings** (`placement.labels`, `placement.taints`). `os` and `arch` are always there. Work selects labels and tolerates taints, for `--on auto` and for swarm tasks alike.
- **The leading daemon filters hosts by the rules, and the host checks them again when it reserves a place.** The labels come with the load, so a host with an older daemon, which would ignore the rules, is never chosen for work that has some.
- **A host the user or the lead names takes the work whatever its taints.** Its labels must still match what the task selects.
- **A task may request CPU and memory.** They reserve room when it is placed, instead of one core and 1 GB. Nothing limits the worker to them.
- **Priority orders the queue, and only a task with `preempt` stops another worker.** The other worker is of the same swarm and of strictly lower priority, and stopping it has to make enough room. It is paused, not ended: it goes on later in the same session and worktree.
- **A failed worker goes on by itself**, twice unless the swarm says otherwise, after 30 seconds and then twice as long each time, up to 5 minutes. It is the same session, so its budget keeps counting. Errors that only repeat are not retried: usage limits, billing, refused logins, conversations that are too long, repeated calls.
- **A host that stays away counts as a retry**, and the task starts over elsewhere unless it names that host.
- **Every step of a task goes into a log** that `kaji swarm events` reads, 5000 rows long. `kaji swarm status` is computed from the stored queue and has no state of its own.
- **`finished_swarm_workers` is a workspace cleanup rule**, off like the others until the user turns it on. It removes a worker's worktree once the task is over and the lead's branch, or the default branch, contains its commits.

## Who may start a turn

A paused or failed worker is an ordinary session, so a person can write to it while its task waits. The start of a turn, under the session's lock, takes the task out of the queue, whoever asked for that turn. The scheduler's own message is dropped when the task is no longer waiting. A task therefore never runs twice.

For the same reason a paused worker looks idle. The cleanup rule asks the queue whether a task is over, not the session.

## What Kaji already covers

| Idea | Here |
| --- | --- |
| Readiness and liveness probes | A host's load says why it takes no work, `/health` answers for the daemon, and a watchdog ends turns that stall. |
| Rolling updates | A daemon is replaced by one new daemon that takes over, and the hosts follow one after another, as in [the local rollout](2026-12-26-local-daemon-rollout.md). `maxUnavailable` and `maxSurge` have nothing to count there. |
| Disruption budgets | An update waits for sessions at work. |
| Namespaces | Projects separate the work. A quota for each project is not part of this. |

## Alternatives considered

- **End the less urgent worker and start its task over**, as Kubernetes does with pods: simpler, with no state between waiting and running. A pod is cheap to repeat, but a worker has spent money and holds unfinished edits.
- **Preempt by priority alone**: no extra parameter. A lead gives priorities for the order of the work and would stop workers without meaning to.
- **Retry with a new worker**: a clean start. It pays for the same context again and leaves the first attempt's commits on a branch nobody reads. It remains the way when the host is gone.
- **Enforce requests as limits with cgroups**: requests would then be true. That works on Linux only, and a build killed for its memory is worse than one that slows a host down.
- **Let the host alone decide about labels and taints**: one place for the rule. A daemon from before this change would accept everything.
- **Let the cleanup rule accept squash merges**, as the rule for merged work does: more worktrees go. The evidence there is a comparison of contents, while this rule skips the protection of unpushed commits and so has to know that the commits themselves are kept.

## Consequences

- A taint on the lead's own computer also keeps its swarm's tasks off it. A shared canvas ignores it, since its workers have to be there.
- A task that no host can match fails when the swarm starts. If its host disappears later, it waits 10 minutes and then fails.
- A lower worker limit still stops nobody, as in [the limits of a swarm](2026-12-26-swarm-limits-belong-to-the-user.md), and nothing is preempted while more workers run than the limit allows.
- A worker that waits for an answer or has subagents at work is never paused.
- `cancelQueue` leaves paused and retrying workers in the queue, because they have begun.
- After a lost host comes back, the first attempt may still be there. The new worker is told its branch.
- The cleanup rule keeps the branch unless git finds it merged, so a branch that only the lead's branch contains stays. It keeps the worktree of a worker without commits when the lead is on another computer.
- Changes to the daemon's settings are now read into a copy. Before, a client could not set a value back to `false` or 0.

## Verification

`swarm_requests_test.go` covers the order, requests, rules and preemption with fake hosts. `swarm_requeue_test.go` covers pauses, retries, restarts of the daemon and messages that arrive in between. `placement_test.go` in `placement`, `server` and `apps/cli` covers labels and taints, and `workspace_cleanup_swarm_test.go` the cleanup on real repositories. Several real computers were not tried together.
