# Agent Note: Failed checks reach the session, with a limit

Status: implemented

## Problem

A session that opened a pull request already watched it and heard of failing checks through the same digest as comments and reviews. That had five faults:

- There was no limit. A check that no change of the session could repair, such as an outage or a flaky test, started turn after turn for as long as the pull request stayed open.
- A run with several failing checks started several turns, one for each digest, while other checks still ran.
- A digest that waited in the queue behind a long turn could arrive about a commit that was no longer the head.
- On GitLab and Gitea a cancelled check counted as failed, so a new push, which cancels the old run, reported a failure.
- The user could not switch it off, and a pull request opened with Ship was followed by no session at all.

## Decision

Failed checks leave the digest and get their own path (`prwatch/checks.go`).

- **Once per run**: a failure is told when every check of the commit has ended, or 30 minutes after the first failure if one hangs. The message names all failed checks with their links, and the ones that still run.
- **Only to a session at rest**: a session that works, waits for the user, for a lock or a usage limit, or has queued messages gets nothing, not even in its queue. The next read, 20 seconds later, tries again with what is true by then. So a report is always about the head commit, and nothing has to be withdrawn from a queue.
- **Three in a row**: after the third report without a pass Kaji adds a row to the conversation instead of starting the session, and that row says how to go on. The count starts over when the checks pass or when the user writes to the session.
- **On by default, one switch**: Settings > General > Session automation > Send failed checks to the session (`send_failed_checks`). It covers failed checks only; comments, reviews and conflicts still arrive.
- **Ship's pull requests are followed by the open session**: the app sends the session that is selected when the button is pressed, and the daemon links the pull request to it as if the session had opened it.
- **Someone else's pull request** that a session watches is reported the same way, but without the request to fix and push.

What a session was told is stored with its watch before the message goes out, so a daemon that restarts does not repeat it.

## Alternatives considered

- **Off by default**: sessions that get reports today would lose them.
- **A limit per commit instead of in a row**: every push starts a new commit, so the loop would never end.
- **Queue the report and drop it when the head moves**: the queue belongs to the user and can be edited and reordered, and a waiting report would make the session read as busy.
- **Ask the forge for the log and put it into the message**: a session has the `ci_logs` tool for it, and most logs are long.

## Consequences

- A session that is busy for hours hears of a failure only after its turn, and not at all if the checks pass in the meantime.
- A rerun on the same commit that fails again is told again where the forge gives it a new ID, as GitHub does, and counts as another try.
- Pull requests opened with `kaji pr create` outside a session are followed by none, as before.
- Triggers of schedules on failing checks are unchanged.

## Verification

`packages/daemon/session/prwatch` tests one report per run, the three tries and both ways to start over, waiting for a busy session, a hanging check, the switch, another author's pull request and a restart. `packages/daemon/session` tests that a report starts only a session at rest and never queues. `TestOpenedPullRequestSendsItsFailedChecksToTheSession` covers the way from opening a pull request to the report, and `TestKajiFailedChecks` the same from the PR pane, with the rows, the notice on desktop and phone, and the switch.
