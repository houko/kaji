# Agent Note: Bots answer in Feishu, Lark and DingTalk

Status: implemented

## Problem

Bots answer in Telegram and Discord, which many teams in China and Japan do not use at work. Their chats are in Feishu, Lark or DingTalk.

## Decision

- `feishu`, `lark` and `dingtalk` are new connector kinds behind the same interface as Telegram and Discord (`packages/daemon/chatapp`), so who can ask, untrusted text, the limit a minute, sessions and masked secrets hold for them without code of their own.
- The bot belongs to an app the user makes in the developer console of the service. The connector keeps the app's ID in `appId` and its secret where the others keep their token. An older app that saves a connector without the ID keeps the saved one.
- Messages come over the long connection of the official Go SDKs, which the daemon opens, so nothing has to be reachable from outside.
- Feishu and Lark are one implementation with two addresses. Their accounts are separate, so they are two kinds.
- Who may ask is matched by Feishu's open ID and DingTalk's staff ID. Feishu does not send the name of a person with a message, and reading it would need the permission to read contacts, so a stranger is listed by the ID.
- An answer cannot mention everybody: `<at` in a text to Feishu is broken up. DingTalk mentions only whom a field of its own names, which stays empty.
- DingTalk gives an address for answers with each message, which holds for a while. It is kept in memory and used only when it is an address of DingTalk. After that, or after a restart, the answer goes through the interface for messages of a robot.
- Both services want a confirmation within seconds, so a message is confirmed first and then handled in order.
- `chatApps` in the daemon's features says that it knows these kinds. Apps leave them out otherwise.

## Alternatives considered

- WeChat: the only interface for personal accounts is the one Tencent made for a single other product, with a login of the user's own account and no published permission for other clients. The account would be at stake, so it is left out.
- Webhooks of both services: they need a public address with HTTPS.
- The replies of the DingTalk SDK: they do not read the error in the answer and leave its connection open, so Kaji sends these requests itself.
- The client of the Feishu SDK for all its services: only the message service is used.

## Consequences

- New dependencies: `github.com/larksuite/oapi-sdk-go/v3` v3.15.0 (MIT) and `github.com/open-dingtalk/dingtalk-stream-sdk-go` v0.9.2-beta.1 (MIT). The last release of the DingTalk SDK without a suffix can end the process while it connects again, which the beta fixes.
- The DingTalk SDK sends the computer's address in the local network when it connects. It has no switch for that.
- Neither service has a sign that an answer is being written. DingTalk tells neither the robot's name nor a page for it, so the connector shows the name of the bot in Kaji.
- Only text is read, also from formatted messages.

## Verification

- `packages/daemon/bots/chats_feishu_test.go` and `chats_dingtalk_test.go` run real sessions through the SDKs against local servers: a conversation, long answers, groups, topics, strangers, a deleted question, an expired address for answers, an address outside of DingTalk, a refused secret and too many connections. No account of any service was used.
- `TestKajiAcceptBots` finds the fields for the app.
