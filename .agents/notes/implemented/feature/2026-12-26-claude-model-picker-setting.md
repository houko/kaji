# Agent Note: The models of Claude Code's modelPicker setting are offered

Status: implemented

## Problem

Claude Code cannot print its models, so Kaji lists the aliases and what it finds in `settings.json`. It read only `model` and the `ANTHROPIC_*` variables. Someone whose gateway serves many models lists them in `modelPicker`, which Claude Code 2.1.242 introduced, and saw none of them in Kaji.

## Decision

- **`modelPicker` is read the way Claude Code documents it**: its rows follow the built-in models with their label and description, a model that is already listed is not listed twice, and `replaceBuiltInOptions` leaves only its rows unless none of them has a model.
- **One source supplies the whole list**: the organization's managed settings files, or else the user's. A project's settings cannot set it.
- **`behavesAs` decides the thinking levels**, so a gateway's name for an Opus model offers the levels of Opus.
- **A list that replaces the built-in models needs a default of its own**: the configured `model` when it is in the list, or else the first row. The built-in default may be a model the organization does not serve.

## Alternatives considered

- **Ask Claude Code for its list**: there is no command that prints it.
- **Read every managed source**: a macOS configuration profile, the Windows registry and settings delivered from claude.ai need their own readers. They are left out until someone needs them, and such a list then does not show in Kaji.

## Consequences

- Where the list replaces the built-in models, a new session starts with a model from the list instead of Opus.
- Kaji does not check whether the listed models exist or whether the account may use them. Claude Code reports that when the session starts.

## Verification

`TestClaudeModelPicker` covers added and replacing lists, rows Claude Code drops, the default, the thinking levels and the order of managed and user settings.
