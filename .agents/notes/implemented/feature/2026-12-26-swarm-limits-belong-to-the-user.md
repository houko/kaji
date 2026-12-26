# Agent Note: The user, not the lead, decides how large a swarm may be

Status: implemented

## Problem

A swarm could have 200 tasks and 64 workers at once without anyone asking for that. The model that leads it chose the size, and all workers spend from one provider account.

## Decision

- **Two settings of the daemon limit the size of every swarm.** `swarm_max_tasks` is 32 and `swarm_max_workers` is 8 by default. The demo picture has 30 parts and still fits. The old constants, 200 and 64, are the most a user can set.
- **Only the user raises them**, in the settings or with `kaji daemon config set`. A call beyond a limit fails with an error that names the setting, so the lead can ask. A task count is not cut silently, because the lead would then believe that all parts are being done.
- **The limits are read at every round**, so a change reaches a swarm that is at work. Running workers are never stopped by a lower limit on their number. Only a task that asks for it pauses one, as [the scheduling of swarms](2026-12-26-swarms-are-scheduled-like-a-cluster.md) describes.
- **`0` means the default, not "no limit"**, unlike the other limits. A daemon that does not know the settings yet also reports 0.

## Alternatives considered

- **A parameter with which the lead confirms a larger swarm**: no trip to the settings. A model sets such a parameter whenever the call fails without it, so it limits nothing.
- **A default budget in turns or dollars for each worker**: `child_session_default_budget` exists for that. It stops work halfway, and many providers report no cost. What a whole swarm may use is limited since, as [the budget of a swarm](2026-12-26-a-swarm-has-a-budget.md) describes.
- **Lower the constants**: smaller change. A user with several computers and a large account could not go beyond them.

## Consequences

- The limit holds for one swarm. Several leads can each run one, and a lead can start another when the first is over. The load of the computers still limits them together.
- An agent with a shell can run `kaji daemon config set` itself. The limit guards against an oversized plan, not against an agent that ignores its instructions.

## Verification

`TestSwarmGrowsAndShrinksWithWorkAndLoad` covers refused calls, the default, and raising and lowering during a swarm. `TestSwarmSettings` covers the ranges.
