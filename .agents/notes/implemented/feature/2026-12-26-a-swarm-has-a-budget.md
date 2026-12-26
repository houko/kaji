# Agent Note: A swarm ends when its money or its time is used up

Status: implemented

## Problem

[The limits of a swarm](2026-12-26-swarm-limits-belong-to-the-user.md) bound how many tasks and workers it has, not what they use. Eight workers that go in circles could spend from one account all night. The budgets of single sessions are off by default and do not add up over a swarm.

## Decision

- **Two more settings of the daemon limit every swarm**: `swarm_max_cost_usd`, 10 by default, and `swarm_max_minutes`, 120 by default. As with the other two, `0` means the default, only the user raises them, and a change reaches a swarm at work. The lead can ask for less.
- **The workers of a swarm share the budget.** The sum is what the user pays, and how it spreads over the workers is not known beforehand.
- **A used-up budget ends the swarm for good.** Waiting tasks are dropped and running workers stopped. The stop is stored with the swarm before anything is stopped, so a restarted daemon goes on with it, and a limit raised afterwards does not revive half of a swarm. The lead must not start another one for the rest without asking.
- **Stopped workers do not count as failed.** An error is told to the lead at once and starts a turn, which would be a turn for each worker. The one message about the swarm names the limit first.
- **Time counts while a worker is at work**, not from the start by the clock. Sleep and waiting for the user are left out, as they are for the time limit of a turn.
- **The session manager enforces it, not the scheduler.** The scheduler rests once the queue is empty, while the last workers go on spending. It asks before every round, so no worker starts between the stop and the next check.
- **The daemon that follows a worker on another host stops it there**, and asks again until the worker is idle. A host that stays away for 2 minutes is given up.

## Alternatives considered

- **Split the budget among the workers when they start**: the limit of a session exists and would hold on other hosts without a link. One hard task would stop while the others leave most of their share unused.
- **Let running workers finish and only start no more**: no work is cut in the middle. A single turn can take hours, and Claude reports its cost only at the end, so the limit would not hold where it matters.
- **Hold the swarm until the user raises the limit**, as a session with a used-up budget is held: nothing is lost. The lead would wait without a word, with worktrees and hosts tied up, while each worker's own card already lets it go on.
- **A deadline by the clock**: no state to keep. A laptop closed over lunch would come back to a stopped swarm.

## Consequences

- Money can go beyond the limit by the turns that run when it is reached, with Claude by all of their cost. A turn that is stopped may never report what it cost. Time is what bounds a worker that never ends its turn.
- A provider that reports no cost is limited by time only.
- The cost of the lead and of sessions that workers start themselves is not counted, and those sessions are not stopped.
- The limit holds for one swarm. A limit for each provider and day is not part of this.
- A crash loses up to a minute of the counted time.

## Verification

`swarm_budget_test.go` in `session` covers money over several workers, a changed setting, time and what does not count, a worker between two attempts, another host, a host that is gone and restarts. The one in `mcp` covers what a lead may ask for and that no task takes a stopped worker's place, and the one in `server` a painting swarm in a running daemon.
