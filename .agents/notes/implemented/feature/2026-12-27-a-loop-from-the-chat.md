# Agent Note: A loop from the chat

Status: implemented

## Problem

A session could already be prompted again and again, but only through a schedule made in Automations or by the agent itself, and it could only end after a number of runs or at a time. Who watches a deploy from the chat had to leave the chat, and then to notice that the work was done.

## Decision

`/loop [interval] <prompt>` in a session opens a small dialog for the interval and the end, and the prompt goes out at once and then again. `kaji loop start|ls|stop` does the same.

- **A loop is a schedule that prompts a session.** It takes a run slot, waits while the session works or waits for a usage limit, and is held by the session's turn limits and cost cap, with nothing of its own beside that. It works for every agent, since the daemon sends the prompt.
- **It always ends**: after a number of runs (10 unless changed), at a time, or on a condition. A condition may never hold, so it comes on top of one of the other two.
- **The session judges the condition.** Each prompt names it and asks for a real check, and for `CONDITION MET: <evidence>` as the last line of the reply once it holds. Only the last line counts, and it needs evidence, so quoting the instruction ends nothing. `Schedule.Until` holds the condition, so schedules, heartbeats and the agents' own tools have it too.
- **The first run does not wait** for the minute in which a schedule yields to somebody who just wrote, because starting the loop is that person's wish.
- **Stop is in sight**: the tray above the message box shows how far the loop is with Stop beside it. Stop ends the loop and lets the run under way finish; the run history stays in Automations. Heartbeats made elsewhere show there too, since they prompt the session just the same.

## Alternatives considered

- **Leaving `/loop` to the agent**: only some have one, and theirs end with their process and are not seen outside the conversation. A daemon without loops still passes the command on.
- **A command alone, with flags for the end**: the end matters most and is the part one forgets the syntax of.
- **A goal**: `/goal` continues the moment a turn ends, for work the session does itself. A loop waits, for something that happens elsewhere.
- **A JSON verdict as for goals**: goals need three answers after every turn, a condition needs one word once.

## Consequences

- An app that does not know conditions drops one when it edits the schedule, as with every field it does not know.
- A run that fails counts, so a loop on a broken session ends.

## Verification

`packages/daemon/schedule` tests the reply that ends a loop, the start, the three ends and Stop, `packages/protocol` the command, `TestCLISessionNamesAgainstADaemon` the CLI, and `TestKajiLoops` the dialog, the tray and `/loop stop` against a real daemon and the demo agent.
