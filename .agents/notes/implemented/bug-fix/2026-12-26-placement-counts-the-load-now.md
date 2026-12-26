# Agent Note: Placement counts the load now and says why

Status: implemented

## Problem

On 2026-12-26 three tasks in a row with `--on auto` went to laptops at 51% and 68% CPU, while `kaji cluster load` called an idle server next. The order of the hosts was right. The server lacked the project, and each time its clone failed: `gh repo clone` asks GitHub's GraphQL API first, and the account had used up its hourly quota. Placement then took the next host and told nobody, so the status and the outcome contradicted each other.

Two more things were wrong with what placement knew and showed:

- The capacity that Kaji showed was the sum of the session limits, one session per core. It offered 67 sessions on a fleet in which one host had a load average of 47 on 20 cores from virtual machines that Kaji does not run.
- A host kept being next until another one was 15 points less loaded, so the least loaded host was often not the one that got the work.

## Decision

- **git clones when `gh` has no API quota left.** It uses gh's account through `gh auth git-credential` and needs no API. Only a rate limit leads there; every other failure of `gh` stands.
- **One order decides both what is next and where work goes** (`placement.Compare`): a host with a free slot before one without, then the lower share of its limits in whole percent, then more free slots, then fewer sessions, then the order of the list, which begins with the daemon that places. No host is preferred for having the project or for being the user's own.
- **`HostLoad.slots` counts the room that is left now.** What the machine has free below its CPU, memory and disk limits, whoever uses the rest, is divided by what a session is expected to take: one core, 2 GB of memory and 2 GB of disk. `placement.session_cores`, `session_memory_gb` and `session_disk_gb` change that for a host whose projects need more or less. By default a session takes at most half of what the caps of a small machine leave to use, or an idle one would show no slot. Reservations are taken off, as the readings do not show them yet. The limit of sessions only caps the result. The daemon counts, so placement, the command line, the app and [the status page](../feature/2026-12-26-status-page-explains-the-fleet.md) name the same number.
- **A load average above the number of cores puts a host last but never closes it.** It raises the score and leaves no slot. This keeps [the rule that an idle host takes work](2026-12-26-an-idle-host-takes-placed-work.md) after a burst, when no other host is better.
- **A host without Git or without a ready agent takes no work**, whatever its load, and says so. No session could start there.
- **Each decision is one line with every host in it**, including those that were passed over and their own words for it. It is in the daemon's log, in `CreateWorkspaceResponse.placedBecause`, with the receipt of a keyed request, and as `why` and `last` in the placement status that `kaji cluster load` prints.

## Alternatives considered

- **Keep the 15 points of lead**: the next host changes less often on screen. Reservations and new sessions already move the load of a host that got work, and alternating between equal hosts spreads it, so the lead only sent work to busier hosts.
- **Refuse work on a host without a free slot**: the slots would then be a promise. A small host would close at half its CPU limit, and a fleet with a little room everywhere would refuse work that it can do.
- **Measure what sessions really use**: the estimate would fit the project. A session uses almost nothing while its model thinks and all cores while it builds, so the measured number says little about the next one.
- **Let the load average close a host**: it would keep work off a machine that swaps. The earlier note removed this because idle hosts stayed closed for minutes after a burst.
- **Never call `gh` for a clone**: one path instead of two. `gh` also adds the parent of a fork as a second remote, which users of it expect.

## Consequences

- [The cloud pool](../feature/2026-12-26-the-cloud-pool-works-within-a-budget.md) creates a node when every host refuses, not when the slots run out: a host with 0 free slots below its caps still takes work before money is spent. Lower caps make it grow sooner.
- A host may be ready with 0 free slots. It gets work only when no host has a slot.
- A daemon that predates slots counts as having one when hosts are ordered, and the status page estimates its slots.
- The next host can still refuse a particular task, since the status does not know the project or the provider. The last decision then says so.
- The lines are in English in every language of the app.
- Swarms keep [their own load rule](../feature/2026-12-26-swarms-are-scheduled-like-a-cluster.md) and gain only the clone.

## Verification

`TestIdleHostWinsOverBusyLaptops` and `TestWhyPlaced` rebuild the hosts of that evening, and `TestFreeSlotsComeFromTheLoadNow` covers the slots and the settings behind them, and `TestGaugeNeedsGitAndAnAgent` the hosts on which nothing can start. `TestCloneGoesOnWithoutAPIQuota` uses a fake `gh` that has no quota left. `model.test.js` checks that the page shows the number of the daemon.
