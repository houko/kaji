# Agent Note: "Press Enter to send" decides what Return does

Status: implemented

## Problem

Settings > General has had a "Press Enter to send" switch that was saved and never read: Return sent the message in every composer of the desktop app whatever it said. `chat.Composer` had no way to choose, so the app could not honour it before nsgo#6166.

## Decision

`workspace.ReturnKey` turns the setting into `chat.Composer.SubmitBehaviorFunc`, and the composers of a session, the split, a side chat and Home use it, so the switch takes effect at once and keeps the draft.

- **Off**: Return starts a line and `mod+enter` sends. The setting's own text names that key, since nothing else on the page would.
- **`mod+enter` everywhere**: Home gets the shortcut action `dispatch.send`, which can be rebound like the others, and a side chat binds the key itself, as it has no shortcut scope. In a session the key keeps its meaning: it steers a running turn, and sends when nothing runs.
- **Permission requests**: while one is open, the composer offers to deny it with the text as the reason. `mod+enter` does that like Return and Send, as it can be the only key that sends; before, it steered the waiting turn with the text and left the request open.
- **Phones and tablets**: Return always starts a line, because a software keyboard has no second key to do it.

## Alternatives considered

- **Remove the switch**: it is the smaller change, but writing several lines with a plain Return is a common wish and the switch already promises it.
- **Bind `mod+enter` only while the switch is off**: the key would then do nothing on Home and in side chats by default, unlike in a session.

## Consequences

- With the switch off, a message to a running session cannot be queued from the keyboard: `mod+enter` steers it, and Send queues it.
- A new composer has to pass `ReturnKey` itself. The scenario `TestKajiReturnKey` covers a session, a side chat and Home.
