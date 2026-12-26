# Agent Note: Token counts cover the whole turn, with cached input apart

Status: implemented

## Problem

The token counts of a turn meant something else for each agent. Codex reported only its last request, so a turn with forty tool calls counted one request of forty-one. Pi, OMP and Muse reported the total of the whole session at every turn. Claude left out everything it read from or wrote to its cache. Goal and child budgets add these numbers up, so a Codex budget hardly counted and a Pi budget counted the first turn again at every later one.

## Decision

`protocol.SessionUsage` holds the tokens of all requests of one turn. `InputTokens` is the input that did not come from the cache, tokens written to the cache included, and `CachedInputTokens` is the rest. Budgets count `InputTokens + OutputTokens`.

- **Running totals become differences**: Codex, Pi, OMP and Muse only offer totals over the session, so their providers subtract the total from before the turn (`tokensSince`).
- **Where the earlier total comes from**: Pi and OMP answer it before the prompt. Codex's first notification of a turn holds the total and the last request, and a resumed thread first repeats the old total under the previous turn's id. Muse has no way to ask, so its total stays in the session's persistence handle.
- **Sub-agent threads of Codex count too**, and never move the context gauge.
- **The context gauge is a different number**: it stays the size of the last request.

## Alternatives considered

- **Sum the last requests of Codex**: it sends a notification again when only its rate limits changed, so requests would count twice.
- **Let cached input count toward budgets**: every request sends the whole conversation again, so a long turn reads millions of cached tokens at a fraction of the price. A budget would then measure the number of tool calls more than the work.
- **Take the difference in the session manager, as for cost**: it cannot tell the agents that report a turn from those that report a session.

## Consequences

- A token budget of a Codex session is used up sooner than before, and one of a Pi, OMP or Muse session later.
- The first turn after the update on a Muse session that is already open misses its first request, since the earlier total is not known.
- Claude's counts are those of the result event's `usage`. Whether they include its sub-agents was not checked.
- The counts of ACP agents are taken as they come, as the use of one prompt with cached input apart. No ACP agent was checked for this.

## Verification

`TestCodexTurnTokens` covers several requests, earlier turns, a resumed thread, a repeated notification and a sub-agent. The fake Pi, OMP and Muse servers of the turn tests carry earlier turns in their totals.
