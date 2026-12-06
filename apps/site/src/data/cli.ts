export type CliGroup = "Agents" | "Daemon & Hosts" | "Workspaces" | "Automation" | "Permissions & Plugins";

export interface CliCommandEntry {
  command: string;
  group: CliGroup;
  description: string;
  example: string;
}

export const CLI_GROUPS: CliGroup[] = ["Agents", "Daemon & Hosts", "Workspaces", "Automation", "Permissions & Plugins"];

export const CLI_COMMANDS: CliCommandEntry[] = [
  {
    command: "kaji run",
    group: "Agents",
    description: "Launch a new coding agent with optional structured JSON output schema.",
    example: 'kaji run --provider claude --output-schema schema.json "Audit auth middleware"',
  },
  {
    command: "kaji ls",
    group: "Agents",
    description: "List active and archived agents with table, json, or yaml output (-o).",
    example: "kaji ls -o table",
  },
  {
    command: "kaji send",
    group: "Agents",
    description: "Send a follow-up prompt (queue, steer, or interrupt) to a running agent.",
    example: 'kaji send ag_9f2a --steer "Skip snapshot tests and fix lint first"',
  },
  {
    command: "kaji wait",
    group: "Agents",
    description: "Block until an agent finishes its current turn or exits.",
    example: "kaji wait ag_9f2a",
  },
  {
    command: "kaji logs",
    group: "Agents",
    description: "Stream or inspect an agent's normalized timeline and tool calls.",
    example: "kaji logs -f ag_9f2a",
  },
  {
    command: "kaji attach",
    group: "Agents",
    description: "Attach interactively to a running agent session from your terminal.",
    example: "kaji attach ag_9f2a",
  },
  {
    command: "kaji inspect",
    group: "Agents",
    description: "Print full metadata, provider state, and checkpoint refs for an agent.",
    example: "kaji inspect ag_9f2a -o json",
  },
  {
    command: "kaji stop",
    group: "Agents",
    description: "Interrupt an active turn or stop an agent cleanly.",
    example: "kaji stop ag_9f2a",
  },
  {
    command: "kaji import",
    group: "Agents",
    description: "Import an existing local Claude Code or Codex session into Kaji.",
    example: "kaji import --provider claude",
  },
  {
    command: "kaji agent mode",
    group: "Agents",
    description: "Switch an agent's permission mode, model, or reload configuration.",
    example: "kaji agent mode ag_9f2a auto",
  },
  {
    command: "kaji archive / delete",
    group: "Agents",
    description: "Archive finished agents out of the inbox or remove them permanently.",
    example: "kaji archive ag_9f2a",
  },
  {
    command: "kaji daemon run",
    group: "Daemon & Hosts",
    description: "Start the pure-Go Kaji daemon serving WebSocket, MCP, and optional Web UI.",
    example: "kaji daemon run --listen 0.0.0.0:6767",
  },
  {
    command: "kaji daemon status",
    group: "Daemon & Hosts",
    description: "Check health, uptime, connected devices, and relay presence.",
    example: "kaji daemon status",
  },
  {
    command: "kaji daemon pair",
    group: "Daemon & Hosts",
    description: "Generate a Noise E2EE kaji://pair link and terminal QR code for mobile/remote pairing.",
    example: "kaji daemon pair",
  },
  {
    command: "kaji daemon set-password",
    group: "Daemon & Hosts",
    description: "Configure authentication password for network-reachable daemon instances.",
    example: "kaji daemon set-password",
  },
  {
    command: "kaji forward",
    group: "Daemon & Hosts",
    description: "Open a multiplexed TCP network tunnel to a remote daemon's workspace port.",
    example: "kaji forward --host build-box 3000:127.0.0.1:3000",
  },
  {
    command: "kaji terminal",
    group: "Daemon & Hosts",
    description: "Attach to a daemon-managed PTY terminal over binary WebSocket frames.",
    example: "kaji terminal --workspace ws_12c4",
  },
  {
    command: "kaji project ls|create",
    group: "Workspaces",
    description: "Register, rename, or inspect git repositories managed by a daemon.",
    example: "kaji project create ~/Workspace/api",
  },
  {
    command: "kaji workspace ls|create",
    group: "Workspaces",
    description: "Create isolated git worktrees with shared directory links and labels.",
    example: "kaji workspace create api --branch feat/rate-limit",
  },
  {
    command: "kaji workspace ship",
    group: "Workspaces",
    description: "Restack, commit, push, and open or update a pull request from a workspace.",
    example: "kaji workspace ship ws_12c4",
  },
  {
    command: "kaji schedule create",
    group: "Automation",
    description: "Schedule recurring cron/interval agent runs with timezone, expiry, and auto-archive.",
    example: 'kaji schedule create --cron "0 9 * * 1-5" --provider claude "Triage overnight CI"',
  },
  {
    command: "kaji schedule hooks",
    group: "Automation",
    description: "Inspect or configure signed inbound webhook endpoints (GitHub, GitLab, HMAC).",
    example: "kaji schedule hooks ls",
  },
  {
    command: "kaji heartbeat",
    group: "Automation",
    description: "Attach a periodic wake-up re-prompt to an existing long-lived agent.",
    example: 'kaji heartbeat create ag_9f2a --every 30m "Check PR review comments"',
  },
  {
    command: "kaji permit ls|allow|deny",
    group: "Permissions & Plugins",
    description: "Inspect and answer pending tool approval requests from the terminal.",
    example: "kaji permit allow perm_77e1",
  },
  {
    command: "kaji provider",
    group: "Permissions & Plugins",
    description: "List configured providers, verify CLI binaries, and inspect tool policies.",
    example: "kaji provider ls",
  },
  {
    command: "kaji plugin",
    group: "Permissions & Plugins",
    description: "Install, list, or remove custom provider and theme plugins.",
    example: "kaji plugin ls",
  },
];
