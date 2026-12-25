# Agent Note: A backup model goes on with a turn whose model fails

Status: implemented

## Problem

A turn whose quota is used up, whose login is refused or whose service stays down ends with an error. A usage limit continues at its reset, which can be days away, and everything else waits for a person, although another model on the same machine could go on. Moving a session to another provider with its history already works, but only by hand.

## Decision

`backup_models` in the daemon's config is an ordered list of up to five models, edited in Settings > Models & permissions. `finishTurn` in `packages/daemon/session/manager.go` hands a turn that failed for good to the first of them that can take over (`packages/daemon/session/backup_model.go`).

- **The list is empty by default**, so no conversation reaches another provider unless its user chose that model.
- **It uses what is there**: the session moves through the ordinary provider switch, which parks the old agent session and hands the chat history over, and the work is queued ahead of everything else as the session's next turn. A turn that did nothing yet gets its prompt again, one that did gets a request to continue. The conversation shows one `model_backup` row in place of the prompt, with both models and the error.
- **What counts as failed for good** is an allow list: usage limits, used-up credit, passing failures whose retries are over, and refused logins or unknown models (`IsRefusedError`). A crash, a full context window or a stop is not on it.
- **Three retries instead of five** while another model is left, since waiting longer is no better than going on.
- **A model is tried once for the same work**, whatever the order of the list.
- **The session stays with the model that worked**, which the composer shows. When none works and the session's own model has a usage limit with a reset, the session returns to it and waits for the reset as before.
- **A provider that does not know the session's permission mode is passed over**, because what it does instead could allow more than the user chose.
- **The turn is not over for those who wait for it**: no error, no attention, no notice to a parent session, and a goal's turn stays the goal's turn without counting twice.

## Alternatives considered

- **Return to the own model with the next message, as Alma does**: each return hands the history over again and most likely meets the same limit first.
- **Swap the provider inside the running turn**: the launch settings, the worker process, the steering channel and the parked session all belong to one provider's turn.
- **A list for each session or profile**: more to set up than the question needs. A session can still be moved by hand.

## Consequences

- `SessionSnapshot` is unchanged. `TimelineItem` gets `handover`, and the config `backupModels`; an older client that saves the config leaves the list alone.
- Older clients and the phone show the row's English text.
- Tokens of a goal turn's failed part are not counted toward the goal's budget.
- An error text the lists do not know ends the turn as before.

## Verification

`TestBackupModelGoesOn`, `TestBackupModelContinuesStartedWork`, `TestNoBackupModelGoesOn`, `TestSessionReturnsToItsOwnModelToWait` and `TestBackupModelFinishesAGoalTurn` cover the choice, the prompts, the limits of the feature, the way back and goals. `TestIsRefusedError` holds the error texts. `TestKajiBackupModel` shows the row and edits the list in the app.
