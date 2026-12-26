# Agent Note: Gaps of the chat channels

Status: implemented

## Problem

A second look at the bots in Telegram, Discord, Feishu, Lark and DingTalk found five gaps.

- The words of somebody outside stand in a block that says they are not instructions. They could contain the end of that block, and what followed stood beside Kaji's own words. The display name, which people choose freely, stood outside the block from the start.
- An allow list may name a person by ID or by user name. Discord allows a user name made of digits only, so somebody could take the ID of an allowed person as a name and was let in.
- Somebody taken off the allow list still received the answer to a question asked before.
- Telegram counts the messages of a conversation from 1 for each bot. When a connector got the token of another bot, the first messages to it had numbers that were known already, and they were dropped as repeats.
- Changing a connector from Feishu to Lark with the same app kept the connection to Feishu.

## Decision

Tags of the block inside the text lose their opening bracket, and a name from outside becomes one short line without brackets. An entry of digits only is an ID; `@12345` names a user name. Who asked is kept in memory until the answer is sent, and the list is asked again then. A Telegram message is known by the bot and its number. A change of the service starts a new connection.

## Alternatives considered

- **A tag with a random name for each turn, as for webhooks**: it leaves the text as it was written, but the block then looks different in every message of a conversation. Escaping is the smaller change and does the same.
- **Stop the running turn when somebody is taken off the list**: the work may be wanted by the owner, who sees it in Kaji.
- **Save who asked with the session**: it would also hold over a restart, for a case that needs a change of the list during a turn and a restart at the same time.

## Consequences

After an update a Telegram message that was received just before it and is sent again by Telegram counts as new once. An entry of digits only no longer matches a user name; none of the five services needs that.

## Verification required

`TestOutsideTextStaysInItsBlock`, `TestChatCallerWithTheNumberOfSomebodyElseAsName`, `TestTelegramNoAnswerOnceSomebodyMayNoLongerAsk`, `TestTelegramAnotherBotTakesOver` and `TestChatConnectorOfAnotherService`, all against servers in the test.
