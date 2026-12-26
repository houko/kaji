# Agent Note: Every daemon records its own tasks and copies those of its hosts

Status: implemented

## Problem

What became of a task is spread over the session snapshot, the workspace, the pull request links and the history of git, on whichever host the work ran. The register of the [control center](../feature/2026-12-26-control-center.md) holds only tasks that were given a key, only their state, and hides them once their session is archived. After an archive, a deletion or the loss of a host nobody can say what was given out, by whom, what came of it and whether anyone checked it.

## Decision

- **One record for each session that was given work** (`protocol.TaskRecord`), in the table `task_records` of `kaji.db`. Nothing deletes rows. A session without a message is no task, and neither is a side chat.
- **Each daemon writes the records of its own sessions.** The events of `eventHooks`, which the event webhook and the control center get too, drive the status and the history. What happens to a pull request comes from the link its session keeps, because a host does not [watch repositories](../feature/2026-12-26-pull-request-events.md) when a control center does it. The rest is read from the session, its workspace and its pull requests when the event is written. A daemon has all of this without a link and without a control center.
- **Each daemon copies the records of its connected hosts** over the links that exist (`task.sync`). Every change of a record gets a revision that only grows, a copy keeps it, and so the highest one is where the next read goes on, after a lost link as after a restart. `task.changed` only says that there is something to read. A daemon hands out its own records and never its copies, so nothing goes round in circles in a full mesh.
- **A task keeps its ID across hosts through labels on its session** (`kaji.task-id`, `kaji.task-key`, `kaji.dispatched-by`). Placement and `control register` write the record as `queued` before a host is chosen, so work that never gets a session is recorded as failed with the reason. The dispatching record then points to the other daemon (`continuedOn`), and a reader sees one task. The ID of a request with an idempotency key is made from that key, so one that is [sent again after a restart](../bug-fix/2026-12-26-dispatched-work-outlives-its-daemon.md) goes on with its record. A moved session keeps its ID; a copied one is a new task.
- **An acceptance check is written where the record belongs**, over the link, so that all copies agree. For a host that is no longer connected the copy is what is left and takes it.
- **The rollout version is found in git**: a merge commit is carried when the commit of the running daemon contains it, and the version is the first release tag with it. The tags are fetched into `refs/kaji/releases/`, apart from the user's own. Only Kaji's own repository has a rollout, because of other projects Kaji does not know what runs.
- **The control page shows no prompt, question text, failure text, note or path.** It can be open to a network, where a link reads it. The RPCs give all of them to a client with `daemon.read` and `workspace.read`.

## Alternatives considered

- **Only the control daemon has the table, filled from the event stream**: one place to write. It misses what happens while it is down beyond the 1,024 events a host keeps, knows nothing of sessions before it was made the center, and takes the whole ledger with it when it is replaced.
- **Ask all hosts when somebody reads**: no copies to keep. A host that is off or was removed takes its tasks along, which is the case the ledger is for.
- **Extend the table of registered tasks**: that one says which session a key belongs to and drops a key that is free again. Most tasks have no key, and history would have to change what the key means.
- **Send each change over the link instead of a hint to read**: saves a request. Each side would then need to know what the other has missed, which the revision gives for free.
- **Take the version of the daemon at the time of the merge as rollout**: needs no git. It names the version before the one that carries the change.

## Consequences

- A daemon stores the prompts' beginnings, titles and branches of all its hosts. Whoever may read its sessions and its state reads those of the fleet.
- A host with an older version has no records until it is updated. `kaji tasks list` says so on stderr, and `hosts` in the JSON does.
- A pull request is followed for 30 days after the session of its task began to link it, also when that is archived, so the event `pr.merged` now comes for those too. A session that was deleted keeps the last known state of its pull requests.
- Records made from sessions older than the ledger know the dispatcher only as far as the session or its workspace tells, and one entry of history.
- `pr.review_requested` is in the history only for sessions of the daemon that watches the repository, because the link does not tell who is asked.
- A session that came to a stop and goes on only when someone says so (`waiting_input`) is recorded as `needs-input`, without a question in `needs`; one without a message yet is `queued`.
- The table grows by about 1 to 4 KB for each task.

## Verification

`task_ledger_test.go` in `packages/daemon/server` runs up to three daemons: a session from its first turn past its deletion and a restart, a database of an older version, hosts that go away, come back and are removed, checks over the link, failed and interrupted dispatch, and a merge up to the release that carries it in a real repository. `session_move_test.go` checks that a moved session stays the same task, `task_records_test.go` in `packages/daemon/store` the revisions, and `tasks_test.go` in `apps/cli` the commands.
