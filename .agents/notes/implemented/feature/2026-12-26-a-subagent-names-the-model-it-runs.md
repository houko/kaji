# Agent Note: A subagent names the model it runs

Status: implemented

## Problem

Claude can start a subagent on another model than its own: the agent's file names one, the call asks for one, or a setting overrides both. Kaji's list of subagents showed only the type, such as "Explore". Whether the work was done by Haiku or by Opus was not visible, although `SubagentEvent.Subtitle` and the row for it existed. Only the demo provider filled it.

## Decision

- **The answer decides, not the request.** Every message of a subagent carries the model that wrote it. `handleSidechain` reports it with the first message, and again when a later message comes from another model, for example after Claude Code fell back to one. What the call asked for is not shown, because a setting or a fallback can overrule it.
- Claude Code's own error messages, which name `<synthetic>` as their model, are left out.
- `claudeModelName` turns `claude-haiku-4-5-20251001` into "Haiku 4.5". A name it does not know, such as one of a gateway, stays as it is.
- The row shows the type and the model, "Explore · Haiku 4.5". Before, a model took the place of the type.

## Alternatives considered

- **Show the model from the call's input**: it is there earlier, but it is empty for most calls and wrong when it is overruled.
- **A field of its own in the protocol**: `subtitle` was made for this and is already stored, sent and compared.

## Consequences

- The model appears with the subagent's first message, a moment after the row.
- Subagents of other providers name no model yet: their events do not carry one.

## Verification

`TestSubagentModelFollowsItsAnswers` covers the first message, a repeated one, an error message and a change of the model. The session test with a helper process checks the name that reaches the reporter, and `TestPhoneSubagentTranscript` the line on the phone.
