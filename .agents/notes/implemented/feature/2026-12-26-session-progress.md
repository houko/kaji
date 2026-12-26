# Agent Note: Sessions report their progress, and one query shows all of them

Status: implemented

## Problem

A manager behind the [control center](2026-12-26-control-center.md) knew that a session was running, waiting or done, and nothing in between. Whether it was still reading code or already testing, how far it was, and what it was missing was only in its conversation. A session that ended its turn with "I need a key" counted as done, and one that had hung for an hour looked like one that worked. Host, branch, pull request and git state each needed another request to another daemon.

## Decision

**A session has a `SessionProgress`**: phase, activity, percent or steps, needs, pull request and test results. It is part of the snapshot, so it is stored, moves with the session and reaches every client.

- **Two sources, the newer one counts.** The session reports with the MCP tool `report_progress` or `kaji session progress`. Its to-do list is read without its help and gives step and activity. Both are kept, and `Now` picks the newer.
- **The instructions of Kaji's MCP server ask for reports**, only in sessions that have the tool. A tool that nothing reminds of is hardly called.
- **A report changes what it names.** `needs` is replaced as a whole, so that `[]` settles them, and a need that is repeated keeps its age.
- **A session that ends its turn with open needs has the state `needs_input`**, not `done`. Everything that exists for a question, `session.question`, `session.stuck` and the list in the digest, then works for it. A need of a session that still works is sent as `session.question` once.
- **A message settles the needs**, when it comes from a person or another session. Notifications and the automatic turns of a goal do not.
- **Texts are cut to one line and redacted** for known secret formats, since they leave the computer through the webhook.

**One query, `control.sessions.request`, returns a `ControlSessionReport` for each session.** The digest has the same shape in `sessions`.

- **Each daemon reports on its own sessions, the center merges.** Only the host can read its git state. The center asks all hosts at once with a limit of 7 seconds, and adds what only it knows: task, host name, title and checks from [its watch of pull requests](2026-12-26-pull-request-events.md).
- **A host that does not answer is no error.** Its sessions are listed as last known, and `incomplete` says what is missing and why.
- **`summary` says the same in plain sentences**, made in one place, so that the CLI, the digest and an agent read the same words.
- **The digest leaves out sessions that finished more than a day ago** and counts them. The query has them all.

**`session.stuck` has reasons**: `no_answer` as before, `no_progress` for a session that works without progress for `no_progress_after` (30m), and `stopped` for one that ended its turn that long ago in a phase that is not finished. It is sent once until there is progress again.

- Progress is a report, a moved to-do list, a new turn or a change of state. Output alone is none, because an agent that repeats a failing command writes a lot of it.
- A session that waits for sessions it started has their progress as its own.
- The time counts from when the center follows the host, and starts again after the computer slept.

## Alternatives considered

- **Derive everything from the conversation with a model**: needs no cooperation. It costs a request for each session and interval, is late, and guesses what the session knows.
- **Use the status comment of the workspace**: exists, and sessions keep it. It is free text for the user, belongs to the workspace and not the session, and has no needs, ages or numbers.
- **Remind a silent session with a message**: would raise the number of reports. It spends a turn of the user's quota and interrupts work that is fine; the manager decides whether to ask.
- **Any output counts as progress**: fewer false alarms in long builds. It misses the loop, which is the expensive case. `lastActivityAt` is in the report, so a reader can tell the two apart.
- **Hosts push complete reports to the center**: a query would answer at once. Git and check results change without an event, so they would be old or cause constant traffic.
- **Every `session.progress` in the default events of the center**: a manager agent would spend a turn on each step of each session. The center therefore sends a change of phase at once and other progress at most every 5 minutes for each session, as the [event catalog](2026-12-27-events-instead-of-polling.md) describes.

## Consequences

- How detailed the reports are depends on the agent following the instructions. Without reports, phase is derived from the state and `phaseReported` is false.
- A session that works on one step for more than 30 minutes without a report is called stuck. The event says since when; `no_progress_after` raises or disables it.
- Hosts need this version to report progress. Older ones are listed with their state and are never stuck for a lack of progress.
- An `event_webhook` without `events` gets `session.progress` too.
- What a session writes about itself is not checked, and readers must not take it as instructions.
- `git` is up to 10 seconds old for a session at work, and up to 10 minutes for one that has done nothing since; `readAt` says when it was read.

## Verification

`session_progress_test.go` in `packages/protocol` covers reports, needs and their ages, and the sentences. `control_sessions_test.go` in `packages/daemon/server` moves the clock by hand for each reason to be stuck, and runs a center with a host through report, query, digest, answer and an offline host. `tools_progress_test.go`, `branch_progress_test.go` and `TestCLIControlCenter` cover the tool, git and the commands.
