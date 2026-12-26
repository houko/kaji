# Agent Note: Improve a prompt before it is sent

Status: implemented

## Problem

A prompt written in a hurry leaves the session to guess: several wishes in one sentence, a limit in passing, typing mistakes. The session answers with a question or does the wrong half, and each of these turns costs the working model. Writing it properly takes the user longer than the request seems worth.

## Decision

"Improve prompt" in the menu next to Send, in the phone's send options and among the composer's commands has the metadata model write the draft anew, in the same language. The new wording takes the place of the draft; a line over the composer says so and holds Undo.

- **Nothing is sent by itself.** The result is a draft like any other, to read, change and send.
- **Typing wins.** The answer only replaces the draft it was asked for. The first change of the text, or sending it, ends the request and drops its answer. The same change takes Undo away afterwards, because going back would lose it.
- **What a prompt refers to stays.** Code in fences and backticks, mentions, links, file paths and a slash command at the start must be in the answer as they were; otherwise the model is asked again, and after three answers it fails with the reason and the draft stays.
- **Each composer has its own.** An answer that arrives while another session is on screen goes into the draft it belongs to, with its Undo.
- The model sees the draft only, neither the conversation nor the attachments, so it has nothing to add requirements from.

## Alternatives considered

- **Improve every prompt on Send**: the session would get words the user has not seen, and every send would wait for a second model.
- **Show both versions side by side and let the user choose**: that is a dialog for a decision that Undo makes in one press.
- **Give the model the conversation too**: "same for the checkout" could be spelled out, but a small model fills gaps with guesses, which then read like the user's wishes. The session has the conversation anyway.
- **An action of its own beside the microphone**: the composer's row was thinned out on purpose, and this is used now and then.

## Consequences

- Undo is kept in memory. After a restart the improved draft is still there, the original is not.
- Stopping drops the answer; the model's turn in the daemon ends by itself.
- Drafts over 24,000 bytes are refused.
- The split view shows the line and Undo for a draft improved in the main composer, but has no menu to start one, as with the other alternate sends.
- The action is hidden on a daemon from before this change, and for clients that may not work in the workspace.

## Verification

`packages/daemon/metadata` tests what a prompt keeps, the second question after a lost file or command and giving up. `TestMetadataGenerationDaemonFlows` covers the request. `apps/kaji/internal/state/prompt_improve_test.go` covers undo, typing and stopping meanwhile, another session on screen, failures and an unchanged prompt, and `TestKajiImprovePrompt` the composer on the desktop and on the phone.
