# Agent Note: Settings show the active host's values or none

Status: implemented

## Problem

The settings of a daemon showed whatever `AppState.DaemonConfig` held. After a switch that is the previous host's config until the new one answers, and an empty config before the first read, which the summaries called "All off". Text fields copied their value once, as the page opened, so they kept the previous host's text and a save wrote it to the new host. The auto-compact switch sent its whole block, instructions included, in the same way. Offline, a switch did nothing without saying so.

## Decision

`AppState.ConfigKnown` reports whether `DaemonConfig` was read from the active host. The parts of Settings that a daemon keeps sit in `hostSettings` or, for single rows among the app's own, in `hostValues` (`settings_host.go`). Both provide `motion.RemoteForm`, which the controls and rows of `motion` read:

- **Not read yet**: a row shows "—" where its value or control stands.
- **Read, but the host does not answer**: the values stay and the controls are disabled.

`hostSettings` puts one line above its part with the reason and the retry the host menu offers. A page of only such settings has one line, whatever its number of sections.

A text field is a `hostField`: the draft, or else the saved value. The draft goes when another host becomes active and when the daemon confirms the save. Voice settings write only the fields that were edited. The profile form empties when another host becomes active, as it names a profile of the one before.

What was asked of a host stays with it: an edit waiting for a config names its host and is dropped if another host's config arrives first, and a late answer to a new preset, the primary bot or the keep-awake mode does not touch the values of the host the app went to.

## Alternatives considered

- **Clear `DaemonConfig` when the host changes**: a few lines. Everything else that reads the config, such as terminal profiles and the auto-compact ring, would see an empty config that looks like a real one, and Settings would still say "All off".
- **A `Disabled` on every control**: explicit at each row. About forty rows need it, and the next one added without it brings the fault back.
- **Keep the drafts of each host**: a half-typed text would survive a switch. Nobody sees that it is waiting there, so it could be saved much later by accident.

## Consequences

- A new setting kept by the daemon belongs inside `hostSettings` or `hostValues`; a text field for one uses `newHostField`.
- What the config does not hold, such as the installed skills and who has access, is read with `hostLoad`, which drops what the host before said and reads again. A question about one of those, with `settingsAsk` or a dialog of its own, goes in the same `forget`, so what it removes is always on the host shown. An answer of a host the app left changes nothing on the page.
- For the moment between a switch and the first read the rows show dashes and the line shows.
- Edits made elsewhere before the config is read still wait for it, as `UpdateDaemonConfigLabeled` describes. One that is dropped because the app went to another host says nothing.

## Verification

`TestKajiSettingsFollowHost` switches between two daemons with drafts typed, then closes them one after the other. `TestDaemonConfigEditWaitingForAHostTheAppLeftIsDropped`, `TestAnswerOfAHostTheAppLeftKeepsTheNewHostsConfig` and `TestKeepAwakeChoiceLeavesTheNextHostAlone` cover late edits and answers. `TestConfigIsKnownOnceTheActiveHostWasRead` and `TestPhoneSettingsOfAnUnreadComputer` cover the state and the phone's rows.
