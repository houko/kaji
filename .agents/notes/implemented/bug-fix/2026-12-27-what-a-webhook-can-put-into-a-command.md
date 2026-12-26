# Agent Note: What a webhook can put into a command

Status: implemented

## Problem

A workflow that starts on a webhook gets the fields of the delivery as `{{webhook_repository}}`, `{{webhook_sender}}` and so on, and its shell steps put them into the command as they are. The signature proves who sent the delivery, not who wrote the words in it: a branch, a repository or a display name chosen by a stranger could end the quotes around the variable and run a command on the computer.

The GitHub and Linear connectors of a bot also had no memory of what they were given. A delivery that was sent twice, by the sender after a slow answer or by somebody who had recorded it, started the same prompt twice. Slack messages and the webhooks of schedules and workflows were already taken once.

## Decision

The variables of a workflow keep letters, digits, spaces and `. _ / @ : # + = , [ ] -`, and no word in them begins with a sign that a shell or a command reads as an option, a comment or an expansion. The same goes for the framed block in `{{webhook}}`. Prompts of schedules, which never pass a shell, keep the values as before.

A connector remembers a GitHub or Linear event for a day, by the sender's delivery id and by the hash of the body. The id is not covered by the signature, so it alone would let a recorded delivery in again under another id. An event the bot could not take, for example because it is paused, is forgotten, and the sender's retry counts.

## Alternatives considered

- **Quote the value for the shell when a step is rendered**: people already write their own quotes around a variable, and quotes inside quotes would break their workflows.
- **Pass the values only as environment variables**: safest, but every saved workflow with `{{webhook_…}}` would stop working.
- **Refuse a delivery with such characters**: a display name with an apostrophe is nothing to refuse work for.
- **Remember the bodies sent to a connector of the plain webhook kind as well**: its senders have no id, and two equal bodies there can be two real events.

## Consequences

A sender named O'Brien arrives in a workflow as OBrien, and an address loses its query. Pressing Redeliver in GitHub within a day after the bot took the event does nothing.

## Verification required

`TestWorkflowVariablesCarryNoShellSyntax` reads the variables, `TestWorkflowWebhookTrigger` delivers a repository name that holds a command to a workflow with a shell step and looks for the file it would make, and `TestSignedEventWakesTheBotOnce` delivers GitHub and Linear events again under the same and under another id, and after a pause.
