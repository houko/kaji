# Agent Note: Terminal text can keep a minimum contrast

Status: implemented

## Problem

Many command line programs choose their colors for a dark background. In a light theme their gray and yellow text is hard to read, and a theme does not help, because the programs send colors of their own.

## Decision

Settings > Appearance > Terminal has a minimum contrast: as programs choose, 3:1, 4.5:1 or 7:1, the ratios of the Web Content Accessibility Guidelines. Text below it is drawn lighter or darker until it is reached.

- **Off by default**: the colors of a terminal stay as they are until somebody chooses a ratio.
- **NSGo draws it**: its terminal view had the setting already. `pkg/workspace` of nsgo-terminal, which holds Kaji's panes, now passes it on (nsgo-dev/nsgo-terminal#40).
- **Imported from Ghostty**: `minimum-contrast` of its config comes along with the rest of the look. A ratio of 1 changes nothing and counts as off.

## Alternatives considered

- **On by default at 3:1, as alma has it**: programs that dim text on purpose would look different after an update, without anybody having asked for it.
- **A switch**: people with low vision need more than the 3:1 that is enough for others.

## Consequences

- The setting belongs to the device, as the rest of the terminal's look does.

## Verification

`TestTerminalLookApply` and `TestTerminalLookTakesConfig` cover the setting and the import, and the terminal look scenario chooses a ratio in the settings.
