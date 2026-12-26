# Agent Note: An idle host takes placed work

Status: implemented

## Problem

Automatic placement refused work with "CPU is over its cap of 80%" on every host while the hosts were idle. The code allowed this in three ways:

- The CPU percent of a host was the higher of its busy share and its one-minute load average per core. The load average stays high for more than a minute after a burst, and on Linux it counts processes that wait for a disk.
- A host that reached its cap accepts work again only 10 points below it, so the slow load average kept it closed even longer than work waited, which was 30 seconds.
- The busy share was measured since the last reading by anyone. When a client watched the machine, placement could get the last second alone and count it for the whole time since its own previous reading.

## Decision

- **The cap is measured against the busy share of the cores.** The load average counts for the cap only where the busy share is unknown. It still [puts an overloaded host behind the others](2026-12-26-placement-counts-the-load-now.md).
- **Placement has a CPU baseline of its own** (`Monitor.loadCPU`), so each reading covers the time since its previous one. The gauge smooths it with a time constant of 20 seconds. From 40%, a full load of 15 seconds does not reach the cap of 80%, and an ended load falls from 100% to the 70% where the host reopens within about 10 seconds.
- **A busy CPU queues the work.** While a host that can do the work is held back by its CPU, the creation waits up to 5 minutes (`placementBusyWait`). Other shortages keep 30 seconds, because sessions, memory and disk are rarely freed by waiting a little.
- **Each round of the wait forgets the refusals that may pass**, so the final error names what is short now.

## Alternatives considered

- **Keep the load average, but only while the cores are busy**: it tells an overloaded host from a full one. Both are closed at any cap, so the difference decides nothing, and its slow fall would delay the reopening again.
- **A stored queue that outlives the request**: work would survive a restart of the daemon. The app and the control center already repeat a creation with its idempotency key, and clients wait 45 minutes for one, so the open request is the queue; [dispatched work outlives its daemon](2026-12-26-dispatched-work-outlives-its-daemon.md) carries it over a restart.

## Consequences

- A host whose processes mostly wait for a disk accepts work, up to its cap of sessions.
- A host that is busy for good refuses work after 5 minutes instead of 30 seconds.
- Each host measures itself, so a connected host reports the old number until its daemon is updated.
- Swarms have their own load rule, which still counts the load average. They queue their tasks anyway; see [swarms](../feature/2026-12-26-swarms-are-scheduled-like-a-cluster.md).

## Verification

`TestLoadAverageDoesNotCloseAnIdleHost`, `TestLoadCoversTheTimeSinceThePreviousLoad`, `TestGaugeRidesOutAShortBuild` and `TestPlacementQueuesUntilTheCPUIsFree`.
