# Agent Note: The prompt of a turn is looked up by turn, not in the last rows

Status: implemented

## Problem

When a turn overflows the context or its model fails for good, the daemon sends the turn's prompt again, after a compaction or with a backup model. It looked for the prompt in the last 500 rows of the conversation. A turn with more rows than that was given up with its error, although long turns are the ones that fill a context.

The app marks up a picture of an earlier message from the bytes in the message. A row keeps 256 KiB, so for a larger picture it has only a marker in place of the bytes, and the markup failed although the file is there.

## Decision

- `turnPrompt` (`packages/daemon/session/usage_limit.go`) reads the rows of the turn with `Store.TurnRows`, which uses the index by turn.
- `ReadPicture` (`apps/kaji/internal/state/picture_markup.go`) reads the file when the bytes in the message cannot be decoded, as the thumbnails already do.

## Alternatives considered

- **Raise the limit of 500 rows**: it fails again for a longer turn and reads rows of other turns that nobody needs.
- **Keep the prompt in memory while the turn runs**: no read at all. After a restart of the daemon, a turn that goes on would have none.
- **Drop the bytes from the message when the file exists**: the marker would not come up. Messages that are stored already keep it, and a picture without a file has nothing else.

## Consequences

The daemon reads every row of a turn that failed, once. For very long turns that is several megabytes.

## Verification

`TestOverflowOfALongTurnCompactsAndSendsThePromptAgain` and `TestBackupModelGoesOnWithALongTurn` fail a turn after 600 tool calls. `TestReadPictureOfAnEarlierMessage` reads a picture that the message holds only a marker of.
