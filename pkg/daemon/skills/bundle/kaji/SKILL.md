---
name: kaji
description: Kaji reference for orchestrating coding agents, workspaces, worktrees, profiles, schedules, and workflows through the Kaji MCP tools or the kaji CLI.
---

Kaji is a local daemon that runs and supervises coding agents (Claude Code, Codex, OpenCode, Gemini CLI, ACP providers, and more), terminals, worktrees, schedules, and YAML workflows. Control it through the `kaji-orchestration` MCP server that Kaji injects into agents, or through the `kaji` CLI. Both talk to the same daemon.

## MCP tools

- `list_workspaces` `{ include_archived? }` lists workspaces with their `id` and `cwd`.
- `list_agents` `{ workspace_id?, include_archived? }` lists agents with status, provider, and title.
- `list_profiles` lists saved agent profiles (provider, model, mode, system prompt, description). Read it before choosing who to create.
- `create_agent` `{ cwd, prompt, provider?, model?, workspace_id? }` starts a new agent with an initial prompt and returns its snapshot (`id`).
- `send_agent_message` `{ agent_id, text }` sends a follow-up turn. The result carries `queuedMessageId` when the message waits in the agent's queue, and `pendingFromSender` lists your other messages still waiting there. `agent_id` also takes a group of your children: `@children`, `@idle`, `@<provider>` (for example `@codex`) or `@workspace:<id>`.
- `list_agent_queue` `{ agentId }` lists waiting messages with their IDs and positions (0 runs next).
- `update_queued_message` `{ agentId, messageId, text }`, `remove_queued_message` `{ agentId, messageId }`, `move_queued_message` `{ agentId, messageId, position }`, `merge_queued_messages` `{ agentId, messageIds }` and `send_queued_now` `{ agentId, messageId }` fix a queue you own: your children's whole queue, or the messages you sent elsewhere.
- `ask_parent` `{ question }` (only for agents created by another agent) asks your parent and ends your turn; `reply` `{ questionId, answer }` answers a child's question and resumes it.
- `wait_for_agent` `{ agent_id, timeout_ms? }` blocks until the current turn finishes and returns the last message. The default timeout is 30 seconds; pass a larger `timeout_ms` for long reasoning turns and call it again if it times out.
- `stop_agent` `{ agent_id }` aborts the running turn.
- `git_status` `{ cwd }` returns branch, dirty state, and diff summary.
- `search_chats` `{ query, workspace_id?, limit? }` searches agent timelines.
- `run_workflow` `{ workflow_id, cwd?, variables? }` starts a saved workflow run.
- `browser_navigate`, `browser_evaluate`, `browser_click`, `browser_type` drive the Kaji in-app browser pane.
- `render_visual` `{ title, html, height? }` shows a self-contained HTML visual in your chat above your reply.

Keep the `id` returned by `create_agent`; every later call needs it.

Some providers start with only the orchestration tools plus `tool_search` and `tool_call`. Search by purpose (`tool_search { query: "terminal" }`) to load the workspace, schedules, pull_requests or browser tools; if they do not show up in your tool list, call them through `tool_call { name, arguments }`.

## Fixing the queue

A message sent to a busy agent waits in its queue until the running turn ends. When you change your mind before it runs, fix the queue so the agent reads one current order: rewrite the message with `update_queued_message`, fold several of your waiting messages into one with `merge_queued_messages` (they must be adjacent and listed in queue order; the earliest keeps its place), withdraw it with `remove_queued_message`, or reorder with `move_queued_message`. Do not send "ignore my previous message". A `QUEUE_CHANGED` error means the message already ran or moved; it includes the current queue, so re-read it before you retry.

## Questions

A child that cannot settle a question on its own calls `ask_parent` and ends its turn instead of guessing or polling. The parent receives an `agent-question` message with a `questionId` and answers with `reply`; the child wakes with an `agent-reply` message. If the daemon sets `ask_parent_timeout_minutes` and nobody answers in time, the child is told to continue on its own judgment.

## Choosing a provider

Call `list_profiles` first and pick the profile whose `description` and system prompt fit the work. Materialize it into `create_agent` by passing its `provider` and `model`, and prepend its system prompt to your briefing when it has one. When no profile fits, use `kaji provider ls` to see which providers are installed and pick one that is available.

## CLI

```bash
kaji ls                                  # agents
kaji run --provider claude --cwd . "Task" # start an agent; --wait streams until the turn ends
kaji send <agent-id> "Follow-up"
kaji wait <agent-id>
kaji logs <agent-id>
kaji stop <agent-id>
kaji workspace ls
kaji worktree create --cwd . --branch feat/x --base origin/main
kaji profile ls
kaji schedule ls
kaji workflow ls | apply <file.yaml> | run <id> | runs | cancel <run-id> | approve <run-id> --choice <id>
kaji skill status | install | uninstall
```

Add `--json` to any command for machine-readable output. `kaji run --worktree <branch>` creates an isolated git worktree for the agent.

## Isolation

Use a worktree (`kaji worktree create` or `kaji run --worktree`) when the agent will edit files in parallel with you or other agents. Use the current directory only for read-only analysis or when the user asks for it.

## Visual replies

Call `render_visual` when a picture answers better than prose: comparisons, benchmark or metric charts, tables with many columns, diagrams, and UI mockups. Keep the reply's text for what the visual does not say. Send one complete HTML document with inline CSS and scripts; chart libraries may load from `https://cdn.jsdelivr.net` or `https://unpkg.com`, but the page cannot fetch data, submit forms, or navigate at runtime, so embed the data in the page. Style it with `var(--kaji-bg)`, `--kaji-surface`, `--kaji-text`, `--kaji-muted`, `--kaji-accent` and `--kaji-border` (or `[data-theme=dark]` selectors) so it follows the user's light or dark theme. `<img>` paths to files in your workspace are inlined, so the visual keeps working after the files move; the stored page must stay under 2 MB. `height` is the card height in points (120 to 640); the user can expand the visual, copy its HTML, or save it.

## Workflows

Workflows are YAML documents saved with `kaji workflow apply`. A linear workflow lists `steps` (kinds `agent`, `shell`, `condition`, `parallel`, `delay`, `gate`). A state-machine workflow declares `initial` and `states`, where each state routes its outcome through `on` to another state or to a terminal (`done`, `failed`, `cancelled`), with `max_loops` and `on.max_loops_exceeded` bounding cycles. Templates use `${{ inputs.x }}`, `${{ steps.<id>.outputs.<key> }}`, and `${{ steps.<id>.outcome }}`. An agent step's outcome is the `outcome` field of a JSON object in its final message, or `ok`.

## Etiquette

- Give every agent a self-contained briefing: it starts with zero context.
- Do not poll in a tight loop. Use `wait_for_agent` and trust it.
- Do not stop, archive, or delete agents you did not create unless the user asks.
