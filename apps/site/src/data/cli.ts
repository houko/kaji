import type { Messages } from "../i18n";

export type CliGroup = keyof Messages["cli"]["groups"];
export type CliId = keyof Messages["cli"]["commands"];

export interface CliCommand {
  id: CliId;
  command: string;
  example: string;
}

// Examples use only flags that exist in apps/cli. `se-9f2a41c8` stands for a full session ID: not every command accepts a shortened one.
export const CLI_GROUPS: { id: CliGroup; commands: CliCommand[] }[] = [
  {
    id: "sessions",
    commands: [
      {
        id: "run",
        command: "kaji run",
        example: 'kaji run --provider claude --worktree fix/login "Fix the login redirect loop"',
      },
      { id: "ls", command: "kaji ls", example: "kaji ls --status running" },
      { id: "send", command: "kaji send", example: 'kaji send se-9f2a41c8 --behavior interrupt "Fix lint first"' },
      { id: "logs", command: "kaji logs", example: "kaji logs se-9f2a41c8 --follow" },
      { id: "wait", command: "kaji wait", example: "kaji wait se-9f2a41c8 --timeout 10m" },
      { id: "stop", command: "kaji stop", example: "kaji stop se-9f2a41c8" },
      { id: "permit", command: "kaji permit", example: "kaji permit allow se-9f2a41c8" },
      {
        id: "question",
        command: "kaji question",
        example: 'kaji question approve se-9f2a41c8 --note "Keep the public API unchanged"',
      },
      {
        id: "goal",
        command: "kaji session goal",
        example: 'kaji session goal set se-9f2a41c8 "All tests in ./api pass" --max-turns 10',
      },
      { id: "queue", command: "kaji session queue", example: "kaji session queue ls se-9f2a41c8" },
      { id: "rewind", command: "kaji session rewind", example: "kaji session rewind se-9f2a41c8 --to 12 --mode both" },
      {
        id: "profile",
        command: "kaji profile",
        example: "kaji profile create reviewer --provider claude --system-prompt-file review.md",
      },
      { id: "import", command: "kaji import", example: "kaji import <provider-session-id> --provider claude" },
      { id: "search", command: "kaji search", example: "kaji search --file src/server/auth.ts" },
      { id: "usage", command: "kaji usage", example: "kaji usage --refresh" },
      { id: "provider", command: "kaji provider", example: "kaji provider models claude" },
    ],
  },
  {
    id: "review",
    commands: [
      { id: "checkout", command: "kaji checkout", example: 'kaji checkout commit --all -m "Add rate limiting"' },
      {
        id: "review",
        command: "kaji review",
        example: "kaji review --session se-9f2a41c8 --scope working_tree --wait",
      },
      { id: "pr", command: "kaji pr", example: 'kaji pr checkout 128 --provider claude --prompt "Review this change"' },
      { id: "forge", command: "kaji forge", example: "kaji forge checks 128" },
      {
        id: "worktree",
        command: "kaji worktree",
        example: "kaji worktree create --branch feat/rate-limit --base main",
      },
      { id: "metadata", command: "kaji metadata", example: "kaji metadata pr --base main" },
    ],
  },
  {
    id: "workspaces",
    commands: [
      { id: "open", command: "kaji open", example: "kaji open ~/code/api" },
      {
        id: "workspace",
        command: "kaji workspace",
        example: "kaji workspace create --isolation worktree --new-branch feat/rate-limit",
      },
      {
        id: "board",
        command: "kaji board",
        example:
          'kaji board add "Add rate limiting" --prompt "Limit each user to 60 requests a minute" --provider codex',
      },
      { id: "file", command: "kaji file", example: "kaji file upload ./logo.png assets/" },
      { id: "terminal", command: "kaji terminal", example: "kaji terminal create --cwd ~/code/api --name tests" },
      { id: "script", command: "kaji script", example: "kaji script ls" },
      { id: "secret", command: "kaji secret", example: "kaji secret set NPM_TOKEN --project <project-id>" },
      { id: "deploy", command: "kaji deploy", example: "kaji deploy apply production" },
      { id: "mcp", command: "kaji mcp", example: "kaji mcp add docs https://example.com/mcp" },
    ],
  },
  {
    id: "automation",
    commands: [
      {
        id: "schedule",
        command: "kaji schedule",
        example: 'kaji schedule create --cron "0 9 * * 1-5" --provider claude "Triage overnight CI failures"',
      },
      {
        id: "heartbeat",
        command: "kaji heartbeat",
        example: 'kaji heartbeat create --session se-9f2a41c8 --every 30m "Check the pull request for new comments"',
      },
      {
        id: "loop",
        command: "kaji loop",
        example: 'kaji loop start "Check the deploy" --session se-9f2a41c8 --every 5m --until "the deploy is live"',
      },
      { id: "workflow", command: "kaji workflow", example: "kaji workflow apply release.yaml" },
      { id: "bot", command: "kaji bot", example: "kaji bot create reviewer --template pr-review --permission ask" },
      {
        id: "studio",
        command: "kaji studio",
        example:
          'kaji studio assign --room engineering --project <project-id> --check "go test ./..." "Fix the login redirect"',
      },
      {
        id: "arena",
        command: "kaji arena",
        example: 'kaji arena launch "Fix the flaky login test" --agent claude --agent codex',
      },
      { id: "skill", command: "kaji skill", example: "kaji skill install" },
    ],
  },
  {
    id: "hosts",
    commands: [
      { id: "host", command: "kaji host", example: "kaji host add --ssh build-box --bootstrap --service" },
      { id: "machine", command: "kaji machine", example: "kaji machine status" },
      { id: "tailscale", command: "kaji tailscale", example: "kaji tailscale login" },
      { id: "forward", command: "kaji forward", example: 'kaji forward 3000 127.0.0.1:3000 --host "<pairing-link>"' },
      { id: "mirror", command: "kaji mirror", example: "kaji mirror se-9f2a41c8 ~/code/api" },
      { id: "tunnel", command: "kaji tunnel", example: "kaji tunnel expose 3000 --provider cloudflared" },
    ],
  },
  {
    id: "daemon",
    commands: [
      { id: "start", command: "kaji start", example: "kaji start" },
      { id: "status", command: "kaji status", example: "kaji status" },
      { id: "service", command: "kaji daemon service", example: "kaji daemon service install" },
      { id: "invite", command: "kaji daemon invite", example: "kaji daemon invite" },
      { id: "plugin", command: "kaji plugin", example: "kaji plugin install git:owner/repo --ref v1.0.0" },
      { id: "ui", command: "kaji ui", example: "kaji ui screenshot kaji.png" },
    ],
  },
];
