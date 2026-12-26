---
name: kaji
description: Kaji reference for orchestrating coding agents, workspaces, worktrees, profiles, schedules, and workflows through the Kaji MCP tools or the kaji CLI.
---

Kaji is a local daemon that runs and supervises coding agents (Claude Code, Codex, OpenCode, Gemini CLI, ACP providers, and more), terminals, worktrees, schedules, and YAML workflows. Control it through the `kaji-orchestration` MCP server that Kaji injects into sessions, or through the `kaji` CLI. Both talk to the same daemon.

A session is one managed conversation with a coding agent, with an ID such as `se-1a2b3c4d`. `create_session` starts one, and every `sessionId` is such an ID.

## MCP tools

- `list_workspaces` `{ include_archived? }` lists workspaces with their `id` and `cwd`.
- `get_current_workspace` `{ workspaceId? }` reads your workspace: its status `comment`, `boardStatus`, provenance, parent and nested workspaces.
- `set_workspace_status` `{ comment?, boardStatus?, workspaceId? }` replaces your workspace's status comment and moves its Kanban column (`todo`, `in_progress`, `in_review`, `done`). See Checkpoints.
- `report_progress` `{ phase?, activity?, percent?, step?, steps?, needs?: [{ kind, text }], pullRequest?, tests? }` tells whoever manages the work how yours goes. See Progress.
- `list_labels` lists the workspace labels; `set_workspace_labels` `{ add?, remove?, workspaceId? }` adds or removes labels on your workspace by name (trimmed and lowercased; a new name creates a label). Reuse an existing name before inventing one.
- `set_workspace_mute` `{ muted, until?, workspaceId? }` mutes your workspace's notifications (until an RFC 3339 time, or until unmuted) while it stays listed; use it for long automated rounds the user does not need to hear about.
- `create_workspace` `{ cwd?, projectId?, createWorktree?, branchName?, parentWorkspaceId?, topLevel? }` creates a workspace; in your own project it nests under your workspace unless you pass `topLevel`.
- `list_sessions` `{ workspace_id?, include_archived? }` lists sessions with status, provider, and title.
- `list_profiles` lists saved session profiles: name, description, provider, model, mode and the start of their instructions. Read it before choosing who to create.
- `create_session` `{ prompt, profile?, provider?, model?, cwd?, workspace_id? }` starts a new session with an initial prompt and returns its snapshot (`sessionId`). `profile` takes a profile's name or ID; the other settings override it. Without a profile or provider the child runs your own provider, model and thinking level, or the ones the user chose for subagents; a provider without a model uses that provider's default model. A child in your project also gets the task rules you were given.
- `send_session_message` `{ session_id, text }` sends a follow-up turn. When it goes to a child of yours, a message wakes you once the child has finished it. The result carries `queuedMessageId` when the message waits in the session's queue, and `pendingFromSender` lists your other messages still waiting there. `session_id` also takes a group of your children: `@children`, `@idle`, `@<provider>` (for example `@codex`) or `@workspace:<id>`.
- `list_session_queue` `{ sessionId }` lists waiting messages with their IDs and positions (0 runs next).
- `update_queued_message` `{ sessionId, messageId, text }`, `remove_queued_message` `{ sessionId, messageId }`, `move_queued_message` `{ sessionId, messageId, position }`, `merge_queued_messages` `{ sessionId, messageIds }` and `send_queued_now` `{ sessionId, messageId }` fix a queue you own: your children's whole queue, or the messages you sent elsewhere.
- `ask_parent` `{ question }` (only for sessions created by another session) asks your parent and ends your turn; `reply` `{ questionId, answer }` answers a child's question and resumes it.
- `ask_advisor` `{ question, advisors? }` asks a stronger model for advice when you cannot decide: a choice, a plan before you build it, or a problem you are stuck on. It gets your conversation, so ask only the question; the advice arrives as a message, and later questions go to the same advisor. `advisors` names the profiles to ask (default `Advisor`, which runs Claude); name several, such as `["Advisor", "GPT Advisor", "Gemini Advisor"]`, to get independent opinions of different models in one message. The user picks their models in those profiles.
- `acquire_lock` `{ resource?, cwd?, reason?, noWait? }`, `release_lock` `{ resource?, cwd? }` and `list_locks` let sessions take turns on the repository or a named resource. See Locks.
- `wait_for_session` `{ session_id, timeout_ms? }` blocks until the current turn finishes and returns the last message; you get no finish message about an end you waited for. Use it only for a short wait, about as long as the default timeout of 30 seconds. See Waiting.
- `stop_session` `{ session_id }` aborts the running turn. You get no message about a session you stop, archive or delete yourself.
- `gather_sessions` `{ sessionIds }` turns the finish messages of several sessions into one that arrives when all of them are done. Use it when you fan work out and need every result before you go on: start the sessions, gather them, and end your turn.
- `swarm` `{ tasks: [{ title, prompt, host? }], maxWorkers?, maxCostUsd?, maxMinutes?, provider?, model?, modeId?, budget?, canvas? }` splits work into 2 to 200 tasks for parallel workers, each in its own worktree off your current commit and with a pointer on your shared canvas, both created for you, on the least loaded of this computer and the connected hosts that have the repository. Give as many tasks as the work has: workers are added while the computers have room, and the rest of the tasks wait. One message brings every worker's last response and branch when all are done; branches from other hosts are fetched into your repository. Commit before you call it, since workers do not see uncommitted changes, and push that commit if other hosts should take part. Then end your turn, and merge the branches when the message arrives.
- `update_swarm` `{ add?, maxWorkers?, cancelQueue? }` adds tasks to your running swarm, caps its workers or drops the tasks that have not started; without arguments it tells how far the swarm is and what it used of its budget. A swarm that used up its money or time ends: running workers are stopped, waiting tasks are dropped, and only the user may raise the limits.
- `swarm` with `canvas: { width?, height?, clear? }` lets the workers paint one picture together instead of changing code. The user sees their pointers move. Give each task a region in pixels, a layer (0 back to 9 front) and the colors, and say what the neighbors paint. Workers use `canvas_draw` and `canvas_look`; you look at the result with `canvas_look` and can start another round on the same picture.
- `subscribe_change_request` `{ url }` watches a pull request: a message wakes you when its checks fail or pass and when it gets comments, reviews, an approval or is closed. `unsubscribe_change_request` `{ url }` stops the watch.
- `git_status` `{ cwd }` returns branch, dirty state, and diff summary.
- `search_chats` `{ query, workspace_id?, limit?, offset? }` searches session titles, messages, tool calls and touched files. Terms and `"phrases"` must all appear, `-term` excludes; fields narrow: `in:title|messages|tools`, `provider:`, `model:`, `status:running|idle|error|attention`, `workspace:`, `project:`, `label:`, `archived:true|false|any`, `pinned:true`, `parent:<sessionId>`, `file:<path or glob>`, `pr:true|false|<number>`, `after:` / `before:` (ISO date, `today`, `yesterday`, `24h`, `3d`, `2w`).
- `find_sessions` `{ path, since?, until?, provider?, includeArchived?, limit? }` answers which sessions changed a file (exact path, directory or glob), newest first, with the turn to open.
- `read_session` `{ sessionId, question, maxChars? }` answers a question from another session's conversation (archived, very long, or `serverId/sessionId` on a connected host) with cited timeline sequences and the findings a later message revised. `get_session_activity` `{ sessionId, query? }` returns raw entries, or the ones matching `query` with context.
- `run_workflow` `{ workflow_id, cwd?, variables? }` starts a saved workflow run.
- `browser_navigate`, `browser_evaluate`, `browser_click`, `browser_type` drive the Kaji in-app browser pane.
- `render_visual` `{ title, html, height? }` shows a self-contained HTML visual in your chat above your reply.

Keep the `sessionId` returned by `create_session`; every later call needs it.

Some providers start with only the orchestration tools plus `tool_search` and `tool_call`. Search by purpose (`tool_search { query: "terminal" }`) to load the workspace, schedules, pull_requests or browser tools; if they do not show up in your tool list, call them through `tool_call { name, arguments }`.

## Waiting

After you hand out work that takes longer than a short wait, end your turn. A message wakes you when a child you started or sent more work finishes, errors, needs permission or is closed, and so does any other session you prompted with `send_session_prompt`. When you need several results together, call `gather_sessions` before you end the turn.

The same goes for events outside Kaji. Do not poll or `sleep` for them: watch a pull request with `subscribe_change_request`, then end your turn.

No message reaches an agent that is not a Kaji session itself. `gather_sessions` is not in your tools then: call `wait_for_session` with a long `timeout_ms`, and again when it times out.

## Fixing the queue

A message sent to a busy session waits in its queue until the running turn ends. When you change your mind before it runs, fix the queue so the session reads one current order: rewrite the message with `update_queued_message`, fold several of your waiting messages into one with `merge_queued_messages` (they must be adjacent and listed in queue order; the earliest keeps its place), withdraw it with `remove_queued_message`, or reorder with `move_queued_message`. Do not send "ignore my previous message". A `QUEUE_CHANGED` error means the message already ran or moved; it includes the current queue, so re-read it before you retry.

## Questions

A child that cannot settle a question on its own calls `ask_parent` and ends its turn instead of guessing or polling. The parent receives an `session-question` message with a `questionId` and answers with `reply`; the child wakes with an `session-reply` message. If the daemon sets `ask_parent_timeout_minutes` and nobody answers in time, the child is told to continue on its own judgment.

## Locks

Sessions that work in parallel take turns on what they cannot share. Without a `resource`, `acquire_lock` locks the repository, one lock for all its worktrees: take it before you merge into or push the main branch or publish a release, then fetch and rebase, finish, and call `release_lock`, also when a step fails. With a `resource`, such as `android-emulator` or `port-5173`, it locks that name for every session of the host; agree on one name per device. Editing and testing in your own worktree needs no lock.

When another session holds the lock you join its queue: end your turn, and a message wakes you once the lock is yours. You cannot wait for a lock while you hold another, so release that first. A holder that sits idle for 15 minutes while others wait loses the lock and is told so. Locks are advisory: Kaji does not stop a `git push` made without one.

## Choosing a provider

Call `list_profiles` first and pick the profile whose `description` and `instructions` fit the work. Pass its name as `profile` to `create_session`: Kaji gives the new session the profile's provider, model, mode, instructions and MCP servers, so do not copy them into your briefing. The mode never goes above your own. When no profile fits, leave `provider` out to run the child like yourself, or use `kaji provider ls` to see which providers are installed and pick one that is available.

## CLI

```bash
kaji ls                                  # sessions
kaji run --provider claude --cwd . "Task" # start a session and wait until its turn ends; --no-wait returns at once
kaji run --profile "Code Reviewer" "Task" # start a session from a profile
kaji control register PROJ-42 --provider claude "Task" # start a session for a task key once; the same key again answers with that session (needs a control center)
kaji control sessions                    # every session on every host: phase, progress, needs, pull request, git; add an ID for all details, --stuck or --needs-input to narrow it
kaji session progress testing --step 3/5 --activity "Fixing the retry test"   # what report_progress does; --need "approval: push to main", --pr <url>
kaji send <session-id> "Follow-up"       # waits for the answer; with --no-wait a message wakes you when a session you started is done
kaji wait <session-id>
kaji logs <session-id>
kaji stop <session-id>
kaji lock ls                             # who holds and waits for what
kaji lock acquire --reason "merge" && git push origin main && kaji lock release   # fails while another session holds the lock
kaji swarm status                       # tasks of the swarms at work: state, host, why one waits
kaji swarm events --limit 50            # what happened to the tasks, newest last; --swarm or --session narrows it
kaji workspace ls
kaji workspace current --json             # read the status comment before replacing it
kaji workspace set --comment "Reproduced the auth failure; testing the credential-chain fix" --status in_progress
kaji workspace create --isolation worktree --new-branch feat/x --parent <workspace-id>
kaji worktree create --cwd . --branch feat/x --base main
kaji profile ls
kaji schedule ls
kaji deploy targets | plan <target> | status <target> | releases <target> | logs <target> --since 10m   # apply, rollback and destroy are for a person
kaji workflow ls | apply <file.yaml> | run <id> | runs | cancel <run-id> | approve <run-id> --choice <id>
kaji skill status | install | uninstall
```

`kaji run`, `kaji send` and `kaji wait` exit with an error when the turn failed, was stopped or timed out, so `&&` after them stops there. Add `--json` to any command for machine-readable output. `kaji run --worktree <branch>` creates an isolated git worktree for the session.

## Run commands

The scripts of a workspace are the run commands the user starts from the Scripts pane. Declare them in `kaji.yaml` at the root of the workspace and keep them right: update the file when you add, rename or remove a command, move a server to another port, or find an entry that no longer works. Leave the file's other sections alone.

```yaml
scripts:
  - id: web
    name: Web app
    type: service
    command: npm install && npm run dev
    healthUrl: http://127.0.0.1:${PORT}/health
  - id: api
    type: service
    command: go run ./cmd/api
    cwd: backend
    servicePort: 8080
  - id: test
    command: npm test
    env:
      CI: "1"
```

- `command` is required, and so is an `id` that no other script has. `cwd` is relative to the workspace root.
- A server is `type: service`. Kaji picks its port and passes it in `PORT`; set `servicePort` only when the port is fixed. Other services are at `KAJI_SERVICE_<ID>_URL`, with the ID in capitals and `_` for other characters.
- Kaji checks that a service accepts connections on its port, or that `healthUrl` answers when you set it.
- Install missing dependencies at the start of a server's command, so it also starts in a fresh worktree.
- Never write a secret into the file. Name the variable and ask the user to add it under Secrets; Kaji passes it to scripts.
- `autoStart` is not supported: nothing starts until the user or a session starts it.

After every change call `list_workspace_scripts` `{ workspaceId }` or run `kaji script ls`. A file that cannot be used is reported as an error, and none of its scripts are listed until you fix it. `start_workspace_script` and `stop_workspace_script` `{ workspaceId, scriptName }` run and stop a script. In a shell, `kaji script start <id> --wait` returns once a service answers, or once any other script ends, and fails when it does.

## Isolation

Use a worktree (`kaji worktree create` or `kaji run --worktree`) when the session will edit files in parallel with you or other sessions. Use the current directory only for read-only analysis or when the user asks for it.

Every worktree has a port of its own in `KAJI_WORKTREE_PORT`. When you start a server in a worktree yourself, use that port instead of the project's default one, which another worktree may hold.

Name the base as a branch (`--base main`), not `origin/main`: Kaji then fetches that branch and starts the new one from what origin has, without moving the local branch. It starts from the local branch when that has unpushed commits or origin cannot be reached.

## Progress

Report with `report_progress` when you start, at each new phase or finished step, at least every 15 minutes of longer work, when you open a pull request, after a test run, and before you end your turn. Send only what changed.

- `phase` is `investigating`, `implementing`, `testing`, `waiting` (for something that ends by itself, such as CI), `blocked` (you cannot go on until somebody helps) or `done` (everything asked for is finished).
- `activity` is one plain line about what you do now. Give `step` and `steps`, or `percent`, only when you know them.
- `needs` lists everything you need from a person: `input`, `approval`, `credentials` or `decision`, each with a text that can be answered without reading your conversation. A message to you settles them; `[]` settles them too. Never write a secret into it.
- A session that is silent for long, or that stops without `done`, `waiting` or `blocked`, is reported as stuck.

## Checkpoints

Your workspace's status comment is what the user sees under it in the sidebar and Fleet while many sessions run in parallel, so keep it a one-line live snapshot of the work, not a log. Update it when you finish a slice, confirm or rule out a hypothesis, hit a blocker that needs the user, or move to another phase (investigating, implementing, verifying, in review), and move the board status with it (`in_review` once a pull request is open, `done` when the work is finished). Read the workspace first (`get_current_workspace` or `kaji workspace current --json`): when the comment holds the user's own goal or instructions rather than an earlier checkpoint of yours, keep its meaning in your update instead of overwriting it.

When you split work across worker worktrees, create them with `create_workspace` (or `kaji workspace create --parent <your-workspace-id>`) so they nest under your workspace and can be archived together with it.

## Visual replies

Call `render_visual` when a picture answers better than prose: comparisons, benchmark or metric charts, tables with many columns, diagrams, and UI mockups. Keep the reply's text for what the visual does not say. Send one complete HTML document with inline CSS and scripts; chart libraries may load from `https://cdn.jsdelivr.net` or `https://unpkg.com`, but the page cannot fetch data, submit forms, or navigate at runtime, so embed the data in the page. Style it with `var(--kaji-bg)`, `--kaji-surface`, `--kaji-text`, `--kaji-muted`, `--kaji-accent` and `--kaji-border` (or `[data-theme=dark]` selectors) so it follows the user's light or dark theme. `<img>` paths to files in your workspace are inlined, so the visual keeps working after the files move; the stored page must stay under 2 MB. `height` is the card height in points (120 to 640); the user can expand the visual, copy its HTML, or save it.

## Workflows

Workflows are YAML documents saved with `kaji workflow apply`. A linear workflow lists `steps` (kinds `session`, `shell`, `condition`, `parallel`, `delay`, `gate`). A state-machine workflow declares `initial` and `states`, where each state routes its outcome through `on` to another state or to a terminal (`done`, `failed`, `cancelled`), with `max_loops` and `on.max_loops_exceeded` bounding cycles. Templates use `${{ inputs.x }}`, `${{ steps.<id>.outputs.<key> }}`, and `${{ steps.<id>.outcome }}`. A session step's outcome is the `outcome` field of a JSON object in its final message, or `ok`.

## Etiquette

- Give every session a self-contained briefing: it starts with zero context.
- Do not poll or `sleep`. End your turn and let the finish message wake you; see Waiting.
- Do not stop, archive, or delete sessions you did not create unless the user asks.
- `kaji deploy apply`, `rollback` and `destroy` are for a person and refuse inside a session. Do not get around that through another terminal or session. Show what `kaji deploy plan <target>` prints and ask the user to apply it in Kaji's Deploy tab or a terminal.
