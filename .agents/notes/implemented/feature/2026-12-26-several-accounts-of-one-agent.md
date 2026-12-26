# Agent Note: Several accounts of one agent

Status: implemented

## Problem

Claude Code and Codex sign in to one account. With a work and a private subscription the user signed out and in again, or kept two setups by hand, and Kaji listed the conversations and the quota of the default one only.

## Decision

- **An account is a provider profile** that extends the agent and names a folder of its own through the agent's variable, `CLAUDE_CONFIG_DIR` or `CODEX_HOME`. Everything that picks an agent can pick it, and a session stays on it.
- **The daemon makes the profile** (`provider.account.add`), because a client never sees or sends the environment of a profile. The folder follows the ID, such as `~/.claude-work`. One that is there already is used as it is.
- **The agent signs in by itself**, in a terminal on this computer or with the shown command on another host. Kaji keeps no credential.
- **Conversations and quota follow the folder.** A profile without a folder of its own still shares those of the agent and does not list them again.
- **Claude Code names its macOS keychain item after the folder**: `Claude Code-credentials-` and the first eight hex digits of the SHA-256 of the path as given. This was read off what version 2.1.358 asks the keychain for.

## Alternatives considered

- **An account to pick beside the agent in the composer**: one more choice for everybody, and every place that names an agent would have to know accounts.
- **Keep the sign-ins in Kaji and swap them in**: Kaji would hold credentials, and two accounts could not work at the same time.

## Consequences

- **A second Claude Code account shows no quota on Linux and Windows.** There the sign-in is in a file, which is read for the default account only. Codex shows the quota of every account everywhere.
- The settings, skills and hooks of the default account do not apply to another one, as the agent keeps them in the same folder.
- Removing an account leaves its folder.
- A conversation cannot move to another account.

## Verification

`TestAccountsKeepTheirConversationsApart`, `TestQuotaOfEachAccount`, `TestClaudeKeychainServiceOfAnAccount`, `TestAddProviderAccount` and the scenario `TestAgentAccount`.
