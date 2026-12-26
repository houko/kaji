# Agent Note: Finished sessions leave the list by themselves

Status: implemented

## Problem

A session between two turns was "idle", whether its work was done, its goal was paused or it never got a message. Finished sessions stayed in every list and count until somebody archived them, so the ones that needed attention were hard to find among them, and a host looked busy with work that was over.

## Decision

`protocol.SessionHookState` is the one place that names a session's state, for the CLI, `/status`, `/control`, the webhooks and the digest. The daemon archives a session that has been finished for `archive_finished_after` (24h by default, `off` for never).

- **There is no idle state.** `done` means that nothing is left to do. `waiting_input` means that the session goes on only when somebody says so: no message yet, a goal that is paused, blocked or at its budget, a limit it stopped at, a turn that was cut off, a queue that does not start, or a proposed move or project rule. `needs_input` stays for open questions and permissions. A session with a message for later is `waiting`. The event type `session.idle` keeps its name, as webhooks subscribe to it, and is sent for `done` only.
- **`SessionStateFinished` decides what counts as active.** `done`, `closed` and `archived` sessions are left out of the active counts.
- **`Finish.At` is when the session became finished**, set in `Store.SaveSession`, which every change passes. `UpdatedAt` cannot serve for this, as a new title or a restart moves it. A new turn clears it, and leaving the archive starts it anew. A record from before has the time of its last change.
- **What the job writes is no use of the session.** `Store.SaveFinishedSession` leaves `UpdatedAt` alone, so the inactivity rule of workspace cleanup does not start over.
- **Unfinished work holds a session and is named in `Finish.Kept`**: uncommitted changes, commits on no remote, an open or watched pull request, a branch that is not in its base, or a repository git could not read. The evidence comes from `cleanupGitState`, which workspace cleanup uses too. Beyond it, `git.UnpublishedCommits` counts commits that are only on the local base branch: a removed worktree does not lose those, but nobody else has them. Lists show it as `done, kept: 2 commits on no remote`. A control center hears of it without a webhook event, as the state did not change.
- **Archiving checks `Finish.At` again under the session's lock**, so a session that got a message while git was read stays.
- **A message brings an auto-archived session back.** To the sender it was a session that is done, not one somebody put away. One archived by hand behaves as before.
- **A task key survives the auto-archive.** Otherwise a manager that gives out the same issue two days later would have it done twice.

### What is left alone

These are skipped without a reason in the list, as they ask nothing of the user:

- **Bots, their groups and Studio** (`kaji.bot_id`, `kaji.bot_role`) go on in their session between two pieces of work, and would start a new one without its memory.
- **Targets of schedules** that are not completed: a heartbeat of an archived session would end.
- **Leads and workers of a swarm, and parents and children**, while one is told about the end of the other or a question between them is open. A worker without such a link is archived like any session.
- **Sessions of a workflow run** that has not ended.
- **Side chats** go with their parent, and one used within the period keeps the parent.
- **Sessions with a goal or background work**, and those in pinned or snoozed workspaces.

Board cards need no exception: a card keeps its column, and sending it back messages the session, which brings it back. Runs of a schedule that start a session of their own are archived like any other.

## Alternatives considered

- **Archive one-shot dispatched work at once**: the list would be the shortest. Whoever dispatched it could not read the answer in the list, and unpushed work would vanish with it.
- **Archive whatever the work in the folder**: simple, and archiving a session deletes no file. The session is the only reminder that the work exists, though, and in a worktree the one that knows what it is.
- **Count the time from `UpdatedAt`**: needs no new field. The daemon itself writes to finished sessions, so some would never get old enough.
- **Compute the reasons when a list is read**: always current. It runs git in every folder for every list, also on hosts that are asked from elsewhere.
- **Keep unread sessions**: nobody has seen their answer. Dispatched work is read by a manager and hardly ever opened, so exactly the sessions this is about would stay.

## Consequences

- In a plain checkout that has uncommitted changes, or stands on somebody's unmerged branch, every finished session is held, also one that changed nothing. Kaji does not know whose changes they are.
- A reason can be 15 minutes old, the time between two passes. The first pass is 10 minutes after the daemon started.
- On the first run after an update, sessions that finished more than a day ago are archived together.
- A pull request that was merged counts only once the daemon has read its state or the base was fetched, as for cleanup.
- Consumers of `state` that compare with `idle` must use `done`. The raw `status` field in JSON, the MCP tools and `status:idle` in the search keep their meaning, which is that no turn runs.

Related: [cleanup deletes landed branches](2026-12-26-cleanup-deletes-landed-branches.md) owns the proof that a branch landed, and [swarms are scheduled like a cluster](2026-12-26-swarms-are-scheduled-like-a-cluster.md) the removal of finished workers' worktrees.

## Verification

`event_webhook_test.go` in `packages/protocol` covers the states. `session_finish_test.go` in `packages/daemon/store` and `auto_archive_test.go` in `packages/daemon/session` cover the time across later writes, restarts, unarchiving and new messages. `session_archive_test.go` in `packages/daemon/server` runs the job over real repositories, over the sessions it leaves alone and over a control center with a registered task.
