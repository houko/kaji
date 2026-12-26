# Agent Note: A tool row shows its status only when somebody must know it

Status: implemented

## Problem

Every step of a session carried its raw status word, such as `completed` or `failed`. A failed step looked like all the others, and a folded group of steps did not say that one had failed. The phone counted failures by its own rule, so it could disagree with the desktop.

## Decision

- **A step that worked shows nothing.** A running one has a spinner, a failed one a red mark with the exit code or the first line of the error, and a waiting or canceled one a quiet word. The accessible name of the row always says the status.
- **The current step is named once.** While the last entry of the conversation is the group the session works on, its title names the step and spins, and the last line only says that the session runs and for how long. Without such a group, as with every row shown or while the call that runs is in an earlier group, the last line names the step, or nothing would. The title stops spinning while the session waits for the user.
- **One mark for every screen.** `ToolStatusMark` (`apps/kaji/internal/ui/theme/tool_status.go`) draws it in the chat, the tracks, the tool details, the bot screens and the phone.
- **One rule for what failed.** `chatview.CallFailed` decides by the status, and for a completed call by the exit code of its command. A canceled call did not fail, whatever its exit code. Folded groups count with the same rule.

## Alternatives considered

- **Translate the status words**: a smaller change. Every row would still say something, and a failure would still have to be looked for.
- **Color the whole row**: easier to see from far away. A long turn with two or three failed searches, which is normal, would look like a disaster.

## Consequences

- A status that this version does not know is shown as the host sent it.
- A new screen that lists tool calls has to use the shared mark and `CallFailed`, or it will disagree with the others.

## Verification

`TestToolStatusMark` checks each status and its accessible name, `TestSummarizeCountsFailedCalls` the rule, and the scenario `TestKajiToolRowStatus` a turn with a finished, a failed, a canceled and a running step. `TestTheCurrentStepIsNotSaidAgain` and `TestKajiStepGroupStaysOpen` check the current step.
