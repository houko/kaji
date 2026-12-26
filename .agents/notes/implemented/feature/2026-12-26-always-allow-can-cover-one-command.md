# Agent Note: "Always allow" can cover one command, and can be taken back

Status: implemented

## Problem

"Always allow" on a shell request allowed the whole shell tool: after agreeing to `go test ./...`, the session could run `rm -rf` without asking. The choice was kept in memory only, so it was lost when the daemon restarted, and nothing showed what had been allowed or let the user take it back except reloading the session.

## Decision

- **A request says what "always" would cover.** The daemon puts `AlwaysRules` into the request and a client answers with `Scope: "command"` to accept them. A client that sends no scope, such as an older one, allows the tool as before.
- **The rules come from the shell parser of auto mode** (`autoreview.CommandRules`), so a script, a pipe or a `cd` inside the workspace is understood the same way in both. A script needs a rule for everything it runs, so `go test ./... && rm -rf .` asks again although `go test` is allowed.
- **Only development tools are covered with other arguments**, by program and subcommand: `go test`, `git commit`, `gh pr create`, one rule for each `make` target. Everything else is covered as the exact command: interpreters, shells, file, container and network tools, subcommands that publish, destroy or run code of the caller's choosing, options that load other code or configuration, also when shortened (`--exe` for `--exec`), paths outside the workspace, expansions, redirections out of the workspace and environment assignments.
- **The subcommands are a list of what may be allowed**, not of what may not. Git alone has dozens that run a program of the caller's choosing (`git difftool --extcmd`), and a tool such as cargo or yarn runs any program that carries the right name.
- **A command rule does not name a tool.** Many ACP agents put the command into the tool's title, so a rule tied to the tool would never match twice.
- **The rules are part of the session snapshot**, so they survive a restart, reach every client and are listed where the session's mode is chosen and by `kaji permit rules`. Reloading a session still clears them, and a session moved to another host starts without them.
- **The agent hears a single approval for a command rule**, and Codex now hears one for every "always" too, as ACP agents and Muse did before: an agent that remembers more than Kaji shows would keep running what the user took back.
- **In auto mode a command rule skips the model review**, because the user judged that command. What the static policy hands to the user, such as credential files and `sudo`, still reaches the user.

## Alternatives considered

- **Match by text prefix**: `go test` would also cover `go test ./... ; curl …`, and `git` would cover everything git does.
- **Let the user write patterns**: precise, but a pattern typed in a hurry is what goes wrong, and the card can only offer something that fits on a button.
- **Keep rules for a project or for good**: asks less, but a grant that outlives the conversation is easy to forget. This stays a choice for one session.
- **Make "always" on the phone narrow as well**: its confirmation says that the tool may do whatever it runs, so it keeps doing what it says.

## Consequences

- A `go test` or `npm test` rule still runs the project's own code, which the agent can change. It narrows what is allowed; it is not a sandbox.
- `git push`, `git checkout`, `rm` and `curl` ask again for every different command line.

## Verification

`TestCommandRules` lists commands and the rules they get. The tests in `session/permission_rules_test.go` cover other arguments, chained commands, exact commands, a tool-wide answer, a restart, taking rules back and auto mode. `TestCLIAllowsOneCommandForTheSession` covers the command line and `TestKajiPermissionRules` the card and the list in the app.
