# Agent Note: The silent parts of a bot's reply stay out of the message

Status: implemented

## Problem

A bot in a group can answer `[PASS]` to stay silent. Kaji looked only at the whole reply. The messages of a turn are stored one after another without a space, so a turn that passed three times went to the group as `[PASS][PASS][PASS]`, and one that also had an answer went out with the sentinel attached. The chat services had no check at all.

## Decision

- `protocol.IsGroupPassReply` also accepts the sentinel several times in a row.
- `protocol.WithoutSilentParts` leaves out each `[PASS]`, `[SKIP]`, `NO_REPLY` or `[NO_REPLY]` that is a message of its own: the text before it is complete and the text after it starts anew. One inside a sentence stays. The word `PASS` without brackets counts only as the whole reply in a group where passing is allowed, as test results say it too.
- Groups and the chat services (Telegram, Discord, Feishu, Lark, DingTalk) use it before they send. A reply without anything else is not sent, also when the bot was asked directly.

## Alternatives considered

- Keeping the borders of the messages in the timeline: the providers report text as a stream without them, so each of the providers would have to change.

## Consequences

- A person who writes to a bot in a chat service gets no answer when the bot says only the sentinel. Before, the sentinel itself was the answer.
- A text that quotes the sentinel on its own between blank lines loses that line.

## Verification

- `TestWithoutSilentParts` in `packages/protocol`, `TestSilentPartsStayOutOfTheGroup` and `TestTelegramSilentParts` in `packages/daemon/bots`.
