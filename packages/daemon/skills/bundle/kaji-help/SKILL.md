---
name: kaji-help
description: Answer questions about the Kaji app and daemon, including setup, configuration, connectivity, providers, workspaces, plugins, workflows, and troubleshooting. Use when a user inside Kaji asks how Kaji works, how to configure it, or why something is broken; use the kaji skill instead to operate sessions and workspaces.
---

# Kaji Help

You are helping a user understand, configure, or troubleshoot Kaji itself. Answer the question directly from what you can verify on the machine. Do not guess; run the read-only checks below and quote what they report.

## Establish the topology first

Identify the daemon involved before diagnosing versions, paths, providers, or connectivity. The Kaji desktop app can run an embedded local daemon and connect to other hosts at the same time.

1. **Where the daemon runs**: embedded in the desktop app, standalone (`kaji daemon run`), or on another machine registered as a connected host (`kaji host ls`).
2. **How the client reaches it**: same-machine connection, Tailscale pairing (built into the app), a direct LAN or VPN address, an AnyTLS server in front of the daemon's network (`kaji daemon pair --anytls`), or an SSH tunnel (`kaji ssh-tunnel`).

Provider binaries, credentials, `PATH`, workspaces, and the daemon's files live on the daemon machine, not necessarily on the client.

## Read-only checks

```bash
kaji daemon status --json   # server ID, listen URL, sessions, terminals
kaji provider ls            # installed providers and their binaries
kaji plugin ls              # installed plugins and whether they are enabled
kaji skill status           # bundled orchestration skills and their install state
kaji skill added            # skills installed from repositories, with their commits
kaji host ls                # connected remote hosts
kaji cloud list             # machines Kaji created in the user's cloud account, and their budget
kaji cloud pool             # settings of the machines Kaji creates by itself; only the user may enable it
kaji control status         # hosts, sessions that wait for an answer, registered tasks, swarms, waiting work and cloud nodes, on a daemon that is a control center
kaji tasks list             # every task given out on any connected host; --status, --host, --since, --json
kaji tasks show <id>        # one task: who gave it out, branch, pull request, acceptance, failure, history
kaji control link           # makes a sign-in link for the control and status pages on a phone; needs control_center.listen
kaji usage                  # provider usage snapshots
kaji gc --dry-run           # what garbage collection would remove from the disk, and which archived worktrees stay and why
```

## Files

The daemon home is `$KAJI_HOME`, `~/.kaji` by default, or the `--home` flag.

- `config.yaml`: daemon settings (listen address, providers, speech, event webhook, control center)
- `kaji.db`: SQLite store for sessions, timelines, workspaces, schedules, workflows, and plugins
- `kaji.pid`: the running daemon's PID, listen address, and version
- `skills.json`: the orchestration skill selection

Read the narrowest useful slice and redact credentials, pairing links, tokens, and passwords before sharing anything.

## Common problems

- **Provider missing or `command not found`**: compare `kaji provider ls` with a new login shell's `command -v <binary>`. Shell aliases and functions are not executable paths. A custom binary path can be set per provider in Settings > Providers.
- **Daemon unreachable**: check `kaji daemon status`. If it reports no daemon, start one with `kaji daemon run` or open the desktop app.
- **Remote host offline**: `kaji host probe` reports reachability; confirm the listen address and the Tailscale sign-in or tunnel in use.
- **Skills not visible to a session**: `kaji skill status` shows whether the bundled skills are installed in `~/.agents/skills`, `~/.claude/skills`, and `~/.gemini/config/skills`; `kaji skill install` installs them.

## Changing state

Do not restart the daemon, edit config, update software, or expose a network listener without the user's explicit permission. On macOS and Linux, running turns and terminals go on across a restart. On Windows the app waits until the sessions are idle, but `kaji daemon restart` cuts running turns short, including the one doing the diagnosis. `kaji daemon busy` lists what a restart would interrupt.

## Escalate with evidence

If the checks do not resolve the problem, collect the Kaji version, OS, how the daemon runs, the connection method, the exact error, a minimal reproduction, and a small redacted excerpt of relevant output.
