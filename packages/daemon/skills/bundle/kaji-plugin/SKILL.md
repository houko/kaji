---
name: kaji-plugin
description: Write, install, and debug Kaji plugins that add slash commands, lifecycle hooks, panels, and themes. Use when the user wants to create or change a Kaji plugin or automate something with plugin hooks.
user-invocable: true
---

# Kaji Plugins

A Kaji plugin is a directory with a manifest and optional scripts. The daemon registers it with `kaji plugin add <dir>` and lists plugins with `kaji plugin ls`.

## Manifest

Put `kaji-plugin.yaml` (or `plugin.yaml`) at the plugin root. `paseo-plugin.json` and `manifest.json` are also read for compatibility.

```yaml
id: release-notes
name: Release Notes
version: 1.0.0
description: Drafts release notes from the current branch
author: Your Name
commands:
  - name: notes
    description: Draft release notes for this branch
    argsHint: "<version>"
    template: "Draft release notes for version {{args}} from the commits on this branch."
  - name: changelog
    description: Print the changelog section for a version
    argsHint: "<version>"
    exec: scripts/changelog.sh
hooks:
  onWorktreeCreate: hooks/setup.sh
metadata:
  kind: command
```

- `commands` become slash commands in the composer. `template` expands `{{args}}` into the prompt sent to the session. `exec` runs a script; its stdout becomes the prompt when there is no template.
- `hooks` maps a lifecycle hook to a script. A script at `hooks/<hookName>.sh` (or `.js`, `.mjs`, `.py`) is discovered without a manifest entry. The daemon runs `onWorktreeCreate` after it creates a worktree.

## Script contract

- `.sh` runs with `/bin/sh`, `.js`/`.mjs`/`.cjs` with `node`, `.py` with `python3`; anything else must be executable.
- The working directory is the workspace (or the plugin directory when there is none).
- Environment: `KAJI_PLUGIN_ID`, `KAJI_PLUGIN_DIR`, `KAJI_HOOK`, `KAJI_CWD`, `KAJI_ARGS`.
- A JSON payload arrives on stdin (for commands: `command`, `args`, `cwd`; for `onWorktreeCreate`: `repoRoot`, `worktreeDir`, `branch`, `baseBranch`).
- Scripts must finish within 15 seconds. Script paths must stay inside the plugin directory.

## Workflows on hooks

A saved workflow with `trigger: hook:<event>` runs when Kaji dispatches that event: `worktree.created`, `session.finished`, `session.error`, or a provider hook event forwarded by `kaji hooks <provider> <event>`. Event fields are available as `${{ event.<field> }}`.

## Developing

1. Create the directory and manifest.
2. `kaji plugin add ./my-plugin`.
3. Run the slash command or trigger the hook, and check the script's output.
4. After editing the manifest, run `kaji plugin add` again to re-register it.

Keep scripts idempotent: hooks can run more than once for the same worktree.
