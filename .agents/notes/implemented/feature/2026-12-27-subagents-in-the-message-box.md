# Agent Note: Subagents in the message box

Status: implemented

## Problem

Claude Code runs the subagent that a message names as `@agent-<name>`, and its own terminal lists them after `@`. Kaji's `@` listed files and sessions only, so the user had to know the names of the subagents in the project, in the own configuration and in plugins, and the prefix that makes one run.

## Decision

- `@` lists the subagents of the session's provider between files and sessions, with their description, and inserts what calls the chosen one.
- The provider finds them, through the new `SubagentLister`, and says for each what a message has to contain, so the app knows nothing about one provider's spelling. Claude Code is the only one with such names so far.
- The list is a request of its own, `provider.subagent_definitions.list`, beside the running subagents of a session. Older apps never ask for it, and an older daemon refuses it, which leaves the list empty. `kaji provider agents <provider>` prints it.
- The files count as Claude Code 2.1.358 counts them, which was tried with an isolated configuration: `.claude/agents` with its folders from the working directory up to the top of the repository, then the user's, then those of plugins as `plugin:folder:name`. A file without a name and a description counts in a plugin only. A plugin is on only where the settings of the user or of the working directory say so.
- Choosing a session of another provider in the same workspace now loads the commands again too, which stayed those of the session before.

## Alternatives considered

- Adding them to the slash commands: older apps would list them after `/`, where they do nothing.
- Taking the names from the first message of a running Claude process: it has no descriptions, and there is no process before the first turn.

## Consequences

- A subagent whose name holds a space is left out, as no message can name it.
- The list is read when a workspace, a session of another provider or a host is chosen, so a file added in between shows after the next such change.

## Verification

- `TestClaudeSubagents`, `TestProviderCatalogRPCs`, `TestCompletions`, `TestCLIContract` and the scenario `TestKajiCompletionTriggers`.
- `@agent-<name>` with a subagent of a project and with one of a plugin, sent to Claude Code the way Kaji runs it against a local stand-in for the API: the request asks the model to start that subagent. A plain `@name` does not.
