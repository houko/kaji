# Kaji

Kaji is a cross-platform native refactor of [Paseo](https://github.com/getpaseo/paseo) built in Go with [NSGo](https://github.com/nsgo-dev/nsgo).

Run, monitor, and orchestrate local and remote AI coding agents (**Claude Code**, **Codex**, **OpenCode**, **Cursor**, **Kimi**, **Pi**, **OMP**, **Gemini CLI**, official provider plugins, custom **ACP** providers, and a built-in **Demo** agent) from a single native interface on macOS, Windows, Linux, iOS, Android, Web, and CLI.

## CEO Studio

**Computer · CEO Studio** — Open the gamepad in the sidebar to enter Skyport. Use WASD or click the plaza to walk, Q/E to rotate the camera and F to approach the nearest employee. You can also click a character to approach them and open their assignment. Switch between Product, Engineering and Launch at the top of the scene.

**Phone · CEO Console** — Connect to the computer running Kaji, open **Settings → CEO Console** and check the host selector. The phone shows the computer’s teams, projects, conversations, changes and milestones. It sends orders and approvals to that computer. The daemon keeps running the team when the console closes. The phone has its own controls and never mounts the 3D scene.

1. Start with **Demo** to rehearse a product launch. Enter a goal such as “Design a one-screen calendar for shift workers” in Product. Set a hiring limit of one to three and commission the team.
2. The lead chooses roles and assignments. Each hire gets a separate child agent conversation. Workers take turns in the same workspace and pass reports to the next person. Open a conversation to answer permission prompts or give feedback. The lead reviews the reports before asking for your decision.
3. Inspect the changes, request revisions with another brief or accept the milestone for XP. Move to Engineering to build, then Launch to check the result. Accept a milestone in each room for a trophy. Acceptance records your decision without merging or publishing.
4. Select a milestone to revisit the team. New commissions on that product use its latest handoff. Choose **New product** to start a separate workspace.

Demo simulates reports and makes no product edits. For actual work, open the lead menu and select an existing Bot or hire a lead with your configured provider. Real turns can incur charges. Employees inherit the lead’s model and permission mode. New leads start in Ask mode. The practice folder is a fresh local directory, Git projects get a separate worktree, and ordinary folders are edited directly. Even a demo commission creates workspace and conversation records.

The desktop scene uses [NSGo Game](https://github.com/nsgo-dev/game) with a perspective camera, a fixed-step game loop and original Kiln models. The GLBs are embedded at build time. To regenerate them with Python 3 and Kiln, run `python3 apps/kaji/internal/ui/studio/models/build.py`, then `kiln check apps/kaji/internal/ui/studio/office.scene.yaml`.

## Architecture

Kaji is organized as a Go workspace (`go.work`) monorepo split into runnable apps (`apps/`) and shared libraries (`packages/`):

- **`apps/kaji/`** — Native cross-platform NSGo app (`main.go`, `nsgo.yaml`, `assets/`, `locales/`, `resources/`, `internal/`):
  - Responsive desktop (`>= 600pt`) and compact mobile (`< 600pt`) shells
  - Left sidebar with multi-host switcher, workspace labels, git diff stats, status dots, context menus, and Command Center (`⌘K`)
  - Desktop task navigator with the main chat pinned above collapsible Working and Completed lists. Select a subtask to switch chats, open it in split view, or inspect a provider transcript. Hiding the sidebar restores individual chat tabs.
  - Orca-style Agent Bots home with Needs You and Working Now queues, Fleet/Kanban supervision, parallel worktree Arena comparison, and one-click lane adoption
  - Home project picker with search by name, path, repository owner or base branch. Pin projects, reorder owner groups and return to a draft on each host. Choose a local base branch for worktrees and Arena lanes, or open Terminal, Diff or Scripts on the original checkout from the desktop dispatch bar.
  - Split/tabbed workspace panes:
    - **Agent Chat** (`ui/chat` + streaming Markdown/Mermaid/Math `ui.TextView`, collapsible reasoning, normalized tool cards, interactive permission prompts, a reorderable prompt queue with draft recovery, rewind, fork, `@file` mentions, slash commands)
    - **Terminal** (`ui/terminal` powered by `libghostty-vt` over binary WebSocket PTY frames)
    - **Code Editor** (`ui/editor` with reactive syntax highlighting, dirty tracking, save/revert)
    - **Diff & Review** (`ui/diff` with Working Tree / Staged / Branch / All / per-turn diff scopes, a changed-file tree beside stacked collapsible file diffs, Hide tests, mark files viewed, Unified/Split reactive toggle, stage/commit, inline review annotations sent to the active agent). Each agent turn pins start and end git checkpoints (untracked files included) under `refs/kaji/checkpoints/<agent>/<turn>/`, so a turn's diff shows exactly what changed in the checkout during it; when several agents run in the same worktree at once, a turn's diff also holds the other agents' edits, and the turn is marked as a shared worktree.
    - **Git & Pull Requests** (`ui/commitgraph`, branch switcher, pull/push, PR creation & merge via `gh`)
    - **In-App Browser** (`core.WebView` workspace tabs with mobile viewport emulation, quick localhost service port links, and a live web view per tab that agents drive through the browser tools)
    - **Scripts** (auto-discovered from `kaji.yaml`, `paseo.json`, `package.json`, `go.mod` with port allocation, `KAJI_SERVICE_<NAME>_PORT`/`_URL` peer service env, TCP/HTTP health probes, process-group shutdown and live logs)
    - **Task drawer** with GitHub Issues, Linear, and Jira work items that start an isolated worktree and preloaded agent prompt
  - Right Explorer sidebar (`Files`, `Changes`, `Scripts`)
  - Full secondary screens: **Projects**, **Schedules**, **Sessions**, **Plugins**, and **Settings** (General, Appearance, Hosts + E2EE Relay + QR Pairing, Providers + Custom ACP, Keyboard Shortcuts)
  - Tri-lingual ICU localization (`en`, `zh-Hans`, `ja`)
- **`apps/cli/`** — Docker-style CLI & standalone daemon binary (`kaji run [--output-schema]`, `kaji ls`, `kaji send`, `kaji stop`, `kaji wait`, `kaji logs [-f]`, `kaji attach`, `kaji inspect`, `kaji import`, `kaji archive`, `kaji delete`, `kaji agent mode|update|reload|detach`, `kaji daemon run|status|pair|set-password`, `kaji project ls|create|rename|delete`, `kaji workspace ls|create|rename|archive`, `kaji terminal`, `kaji schedule create|ls|inspect|logs|pause|resume|run-once|update|delete|hooks`, `kaji heartbeat`, `kaji provider`, `kaji permit ls|allow|deny`, `kaji plugin`); global `-o table|json|yaml`, `-q`, `--no-headers`, and `--host`/`KAJI_HOST` accepting host:port, ws:// URLs or pairing links
- **`packages/protocol/`** — Paseo-compatible WebSocket wire protocol (JSON text envelopes + binary terminal & file transfer frames) and shared diff ranking (`diffrank`)
- **`packages/sshtunnel/`** — SSH transport (`ssh -W`) and remote host bootstrap helpers
- **`packages/relay/`** — End-to-end encrypted relay crypto (`Noise_NK_25519_ChaChaPoly_SHA256` + legacy NaCl `box` fallback + `kaji://pair` QR offer encoding)
- **`packages/client/`** — Cross-platform Go SDK & WebSocket driver (including `TerminalConn` adapting binary terminal frames to `io.ReadWriteCloser`)
- **`packages/daemon/`** — Pure-Go self-hosted daemon:
  - SQLite (`modernc.org/sqlite`) owned agent timelines, directory sync sequences, workspace labels, schedules, and plugins
  - Multi-provider agent runtime (`claude`, `codex`, `acp`, `demo`) with permission flow, prompt queueing, rewind, and fork
  - Built-in MCP orchestration server (`/mcp/agents`) via `github.com/modelcontextprotocol/go-sdk`, injected into every launched agent with a per-agent capability token: subagents, `send_agent_prompt` with queue/steer/interrupt, finish/error/permission notifications back to the parent, workspaces, scripts, terminals, schedules and providers (tool groups and per-provider `kaji_tools` policies in `config.yaml`); Paseo's `browser_*` tools (tabs, ARIA snapshots with element refs, ref actions, waits, logs, screenshots) are brokered to registered browser hosts and enabled by the `browser_tools` setting; agent processes also get `KAJI_AGENT_ID`, `KAJI_AGENT_CWD` and `KAJI_WORKSPACE_ID`, so `kaji run` / `kaji send` from inside an agent act as that agent
  - Real PTY terminal manager (`creack/pty`), Git/worktree service, workspace file explorer, script runner, and a cron/interval scheduler for new-agent schedules and heartbeats that re-prompt an existing agent (time zones, max runs, expiry, per-run workspaces, archive on finish), plus event triggers: signed inbound webhooks (`POST /hooks/schedules/<endpoint>`, GitHub, GitLab token or generic HMAC presets) for schedules and `webhook:` workflows, and pull request change triggers
  - Metadata generation: one-shot structured LLM calls through the configured providers draft commit messages, pull request text, and first-prompt workspace titles and worktree branch names (Automatic or Manual model list, host-wide and per-project `paseo.json` / `kaji.yaml` instructions)
  - Connected hosts and remote access: outbound relay v2 presence (one isolated session per client connection), connected-devices list with disconnect, persistent links to other daemons with serverId pinning and routed sessions (`hub.route.*`, MCP `list_hosts` + `server_id` delegation), per-port tunnel exposures with workspace script tunnels, a multiplexed TCP network tunnel (`kaji forward`), and SSH hosts in the app (`ssh -W`)

## Development

```sh
# Run the native app (auto-starts embedded local daemon on desktop)
go tool nsgo dev apps/kaji

# Run in the browser (WebAssembly)
go tool nsgo dev -target web apps/kaji

# Run all workspace Go tests
make test

# Run all headless NSGo app + UI E2E tests
go tool nsgo test apps/kaji

# Run tests in a real native macOS window
go tool nsgo test -target macos apps/kaji

# Vet all configured targets
go tool nsgo check apps/kaji

# Run the standalone daemon / CLI
go run ./apps/cli daemon run
go run ./apps/cli run --provider demo "Summarize this repository"
```
