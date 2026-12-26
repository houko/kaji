# Agent Note: Update all agents with one press

Status: implemented

## Problem

The daemon could look for a newer version of an agent and run its updater, but only from the page of that one agent and only after a press on "Check for updates". Nobody saw that an agent was behind. Only Claude Code, Codex, Pi and OMP had a check. An agent from npm or uv, such as Gemini, Kimi or Qwen, said that there was none.

## Decision

- **The list of agents looks by itself when it opens.** `provider.check_updates` existed without a caller. The daemon keeps each answer for an hour, four on battery, so opening the page again asks nobody. `KAJI_PROVIDER_CATALOG_REFRESH=manual` turns this off, as it does for models.
- **A row above the list names the outdated agents and updates them in turn.** It shows only while there are any. One that fails does not stop the others. Its error names it, and it stays in the row, so that it can be tried again.
- **The package manager stands in where an agent has no check of its own.** `packageSourceOf` follows the program's symlink into the tree of npm, uv, pipx or Homebrew, which names the package. The registry of that manager has the newest release, and the manager updates it. npm runs with the prefix the agent lies in, so a second Node installation is not touched. The agents' own checks and updaters keep precedence.
- **An agent at work is left alone.** npm replaces the files under a running program, and one that loads a part later then breaks in the middle of a turn. With `whenIdle` the daemon refuses while a session works with that program, under any profile, and the result says so. The button on an agent's own page still updates at once.
- **One update runs at a time**, as two runs of npm or Homebrew trip over each other's lock.

## Alternatives considered

- **A queue in the daemon that goes on without the client**: it would survive a phone that is put away. It needs state, events and a way to cancel for something that takes a minute, and a press later goes on where it stopped.
- **Look for updates on a timer and notify**: agents release almost daily, so there would nearly always be a notification.
- **A fixed table of package names**: it misses custom agents and is wrong when somebody installed an agent in another way.

## Consequences

- An agent whose install says nothing about its origin, such as Cursor's own installer, still has no check, and so it is not part of the row.
- pnpm, Yarn, Bun and mise trees are not recognised, and neither are npm's command files on Windows.
- An agent started through `npx` or `uvx` gets its version from that command and is not checked.

## Verification

`TestPackageSourceOf` covers the install trees, and `TestUpdateWithThePackageManager` an npm install with a stand-in for npm and for its registry. `TestAgentAtWorkIsNotUpdated` covers the session at work, `TestCLIProviderUpdateAll` the command, and `TestKajiAgentUpdates` the row in the app. The real registries and managers were not run.
