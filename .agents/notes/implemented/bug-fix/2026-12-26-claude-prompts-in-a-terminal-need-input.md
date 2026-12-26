# Agent Note: Claude's prompts in a terminal show as "needs input"

Status: implemented

## Problem

Of Claude Code's notifications only `idle_prompt` counted as waiting for the user. While a permission prompt was open, its terminal looked busy and nobody was notified.

## Decision

The notifications `permission_prompt`, `elicitation_dialog` and `elicitation_url_dialog` report needs-input as well. Kaji also installs `PostToolUse` and `PostToolUseFailure` for Claude, which report running.

- **Why the tool hooks**: Claude has no hook for the answer to a prompt. Without them the terminal would keep "needs input" for the rest of the turn, and its end would raise no "finished".
- **Tools of subagents and interrupted tools report nothing**: they can finish after the turn's last `Stop`, or without one, and the terminal would look busy for good.

## Alternatives considered

- **The `PermissionRequest` hook**, as for Codex: it comes at once, while the notification waits about six seconds. It also runs for calls that another hook answers or that are refused without a prompt, and not for the network prompts of the sandbox. A push for a prompt that nobody has to answer is worse than six seconds.
- **`async` tool hooks**: they would not slow a tool call, but a late report could arrive after `Stop`.

## Consequences

- Each tool call of Claude in a terminal runs `kaji hooks` once more, as it does for Codex.
- After an approval the terminal shows running once the approved tool has finished, not when it starts.
- After the user approves a tool of a subagent, running comes back with the next tool of the main conversation.

## Verification

The tests of `packages/daemon/terminal/agenthooks`, of the tracker in `packages/daemon/terminal` and of `kaji hooks` in `apps/cli/internal/automationcmd`. What the events mean is taken from Claude Code's hooks reference (2.1.358).
