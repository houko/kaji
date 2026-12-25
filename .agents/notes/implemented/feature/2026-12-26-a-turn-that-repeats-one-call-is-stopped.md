# Agent Note: A turn that repeats one tool call is stopped

Status: implemented

## Problem

A model can get stuck on one tool call: the same input, the same result, again and again. The stall watchdog counts every tool call as progress, so such a turn looks healthy, and the time and cost limits of a turn are off by default. An unattended session then runs until its usage limit.

## Decision

`repeatGuard` in `packages/daemon/session/repeat_call.go` watches the finished calls of a turn and stops the turn when `turn_repeat_calls` of them in a row (20 by default, 0 for off) have the same tool, input, status and result.

- **Only what Kaji knows in full counts.** A provider that reports a tool without its arguments or without its result cannot be told apart from one that does something new each time. Such a call resets the count, as does any other call in between.
- **Tools that may well repeat never stop a turn**: those that wait or look for a change (`sleep`, `BashOutput`, `wait_for_session`, anything named status, logs or queue), and those that act on a page, a screen or a terminal, since the picture they return is not part of the result Kaji keeps.
- **A pause of more than 30 seconds between two calls starts the count again.** A stuck model calls again as soon as it has the result; one that waits for something lets time pass. The pause is measured from the end of one call to the start of the next, so a slow command that is repeated at once still counts.
- **A command that asks outside never stops a turn**: `gh`, `curl`, `kubectl`, `ps` and the like, also inside a script or `bash -lc`. Their answer can change while the agent does nothing, so twenty `gh pr checks` in a row are polling. The pause alone does not cover this, since an agent that polls without `sleep` calls again within seconds.
- **The turn ends like a stalled one**: status error, a follow-up message starts the next turn, and a goal becomes blocked with the reason.
- **The row carries `ErrorCodeTurnRepeated` and `TurnRepeat`, never a `TurnLimit`.** A client reads a `TurnLimit` of an unknown kind as a used-up budget in US dollars and offers to raise it. It shows an unknown error code with the row's English text, which names the tool and the count.
- **A client that predates the setting must not change it**: `set_daemon_config_request` keeps the current value when the field is missing.

## Alternatives considered

- **A new `TurnLimit` kind**: it would bring the card with "Continue once" for free. Clients already in use would show a wrong reason and a button that changes nothing.
- **Warn first and stop later**: the agent does not read timeline warnings, and a person who watches sees the repeated rows anyway.
- **Compare only the input**: it catches loops whose output carries a time or a counter. It also stops an agent that checks a build it does not wait for.

## Consequences

- A loop whose result differs in a detail, such as a duration, is not found.
- Codex reports MCP calls and file changes without a result, and NSGo Bot reports no input, so a loop of only those calls is not found there.
- A model that is stuck on a command such as `curl` or `docker build` is not found, nor is one that takes more than 30 seconds between calls.
- A project's own polling script, or a local file read over and over without a pause, still stops the turn after twenty calls. `turn_repeat_calls` raises the number.

## Verification

`TestRepeatGuardCountsOnlyIdenticalCallsInARow` covers what counts, `TestTurnRepeatingOneCallIsStopped` a stopped turn, its row, the next turn and the guard turned off, and `TestConfigFromAnOlderClientKeepsTheCaps` the older client. `TestKajiTurnRepeatGuard` shows the stop in the app with the demo agent.
