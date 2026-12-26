# Agent Note: Hours in which a board starts nothing

Status: implemented

## Problem

Auto-run starts the next card the moment one finishes, at any hour. Whoever shares an agent's limits with their own work, or pays more at some hours, had to turn auto-run off and on by hand.

## Decision

A board has pause hours (`BoardAutoRun.Pause`), written as `14-18, 22:30-6` and kept as `14:00-18:00, 22:30-06:00`. Within them auto-run starts nothing. The settings of the board hold them, and `kaji board autorun --pause`.

- **They belong to auto-run**: they change through `board.autorun.set`, which needs the permission for automation, since clearing them starts work. An edit of the board keeps them, and so does an app that does not know them, as the request leaves out what it does not change.
- **Only starts wait**: a session that works is not stopped, and a card started or sent back by hand runs.
- **The clock is that of the daemon's computer**, which is also where the agents run. The daemon tells clients until when a board rests (`PausedUntil`), so an app in another time zone needs no table of zones, and sends the board again when the hours begin and end.
- **The whole day is refused**, as that is auto-run turned off.
- **Forgiving in what it reads**: hours without minutes, the wide digits and signs of East Asian input methods, commas, semicolons or spaces between ranges.

## Alternatives considered

- **Hours for the whole daemon**: schedules have their own times, and one board can be for the night while another is for the day.
- **A list of time pickers**: two pickers per range and a row per range, for something set once in one short line.
- **Hours in which it does start**: the pause is the exception, and an empty field then means what it meant before.

## Consequences

- Auto-run looks once a minute, so the first card starts within a minute of the end of the hours.
- On an older daemon the app hides the field and the command refuses.
- In the night the clocks change, a range that ends in the skipped hour ends with it.

## Verification

`packages/protocol` tests what is read and when a pause ends, `packages/daemon/boards` that nothing starts within the hours, that a card started by hand does, that clients are told and that older requests keep the hours, `TestBoardEditCLI` the command and `TestKajiAcceptFleetHome` the field and the header.
