# Agent Note: The composer says what Return does while a session works

Status: implemented

## Problem

While a session works, Return queues a message and another key steers the running turn. The desktop composer showed neither. Only some providers can take a message into a turn, and the app did not know which.

## Decision

The placeholder of the composer changes while a turn runs (`runningPlaceholder` in `apps/kaji/internal/ui/workspace/composer_controls.go`). It names Return and the key of `composer.send.alternate` as the user has set it. A permission that waits goes first. With "Press Enter to send" off, Return starts a line, so the text names only the other key.

- **Wire**: `ProviderSnapshotEntry.Steers` says that a message can join a running turn. It is optional, and a daemon without it leaves it false, so the composer then speaks of the queue alone.
- **Every way to a snapshot sets it**: `markSteering` runs in `decorate` and in the fast path of `Registry.Snapshots`. A new path must call it too.
- **The composer follows the session on screen**: `showSession` gives it the provider, model, mode and thinking level, also when a workspace is opened from the sidebar. What was chosen for another provider is dropped.

## Alternatives considered

- **A line of text below the composer**: it stays visible while you type. It takes a line from every conversation for something most people need once.
- **A list of steerable providers in the app**: no change of the protocol. The list would have to follow every daemon version, and a provider the user has defined takes the ability from the one it extends, which only the daemon knows.

## Consequences

- The text goes away with the first letter you type.
- The button below the composer names the thinking level, and a narrow window cuts the mode first.

## Verification

`TestComposerSaysWhatReturnDoes`, `TestComposerTakesTheSettingsOfTheOpenAgent` and `TestSnapshotsSayWhichProvidersSteer` cover the three parts, and `TestKajiComposerSaysWhatReturnDoes` the whole against a daemon.
