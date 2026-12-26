# Agent Note: Shortcuts for your own messages and for a closed browser tab

Status: implemented

## Problem

In a long conversation the prompts are the landmarks, but only the pointer could reach them. A browser tab closed by mistake was gone with its address.

## Decision

- **Previous and next message** (`chat.prompt.previous`, `chat.prompt.next`) scroll the focused conversation, main or split, to the user's message before or after the one at the top. After the last one, the conversation follows its end again.
- **They work while the composer has the focus**, where these keys otherwise edit text. `ShortcutAction.InText` marks such an action, and its key is bound with `core.KeyAlways`.
- **Reopen closed tab** (`browser.tab.reopen`) brings back the tab the user closed last, at its old place. The app remembers 25 tabs until it quits. Blank tabs are not remembered, nor are tabs that a session closed, since the user did not close them.
- The shortcuts can be changed in Settings and have rows in the command center, which are disabled while they have nothing to act on.

## Alternatives considered

- **Leave the keys to a focused input, as other shortcuts do**: the composer nearly always has the focus in a conversation, so the shortcuts would seldom work.
- **Store closed tabs on the device**: addresses the user has closed would outlive the app without a way to clear them.

## Consequences

- A reopened tab loads its address again. Its history, form contents and scroll position are gone.
- Typing without a focus does not reach the composer. NSGo has no key event for a window in which nothing has the focus (nsgo-dev/nsgo#6252), and shortcuts for all letters would break the input of Japanese and Chinese.

## Verification

`prompt_keys_test.go` in `internal/ui/workspace` covers the step between messages and the keys in a conversation. `browser_reopen_test.go` in `internal/state` covers order, place, the limit and the tabs that are not remembered.
