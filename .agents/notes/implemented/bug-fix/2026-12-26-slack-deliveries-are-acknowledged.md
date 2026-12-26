# Agent Note: Slack deliveries are acknowledged, also those a bot ignores

Status: implemented

## Problem

A person who is not in "Who can ask" was answered with status 403. Slack takes every status but 2xx for a failure. It sends the event again up to three times, and when most deliveries of an hour fail it turns the app's event subscription off. In a channel where many people write and few may ask, the bot then stopped hearing those few too.

Slack also reports one message twice when it mentions the app in a channel whose messages the app reads, as `app_mention` and as `message`, and repeats an event that is not answered within three seconds. Each of them woke the bot.

## Decision

- **A signed Slack event from somebody who may not ask is answered with 200 and `ignored`**, with the reason in the body. The bot does not see it.
- **A message is taken once**, by its channel and time stamp, which are the same in both events. The claim is kept in the table of webhook deliveries and lasts as long as theirs. It is given back when the bot could not be woken, so Slack's retry gets through.

## Alternatives considered

- **Use the `event_id`**: it is the same in a retry, but differs between `app_mention` and `message`.
- **Acknowledge GitHub and Linear callers too**: neither turns a webhook of a repository off for a 403, and their delivery log shows the reason to the owner there.

## Consequences

- An owner who tests the rules from Slack sees no error in Slack's log and has to look at the body of the answer.
- A bad signature is still answered with 401, and a paused connector with 403.
