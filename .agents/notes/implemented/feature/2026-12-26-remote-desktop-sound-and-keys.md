# Agent Note: Sound and keys of the remote desktop

Status: implemented

## Problem

The remote desktop on a phone had a bar with Esc, Tab, the arrows and the modifiers. A modifier was let go after the next key, so holding Shift for several arrows needed a tap before each. Function keys, Home, End, Page Up, Page Down and forward delete could not be sent at all, and the usual shortcuts took three or four taps. The computer's sound always played on the viewing device, with nothing to stop it but that device's volume.

## Decision

- A modifier goes through three states: off, held for the next key, and held until it is tapped again. A tap on a modifier that is held for the next key locks it. A line under its sign marks the third state.
- `fn` swaps the shortcuts for F1 to F12 and the arrows for Home, Page Up, Page Down, End and forward delete. It stays on until it is tapped again, since these keys are often wanted more than once.
- A strip above the keys holds undo, redo, cut, copy, paste, select all, switching apps and, where the system has a key for it, its search. They are the keys of the other computer's system: Command on macOS, Control elsewhere, Control+Y for redo on Windows. They go out as they are, whatever modifier is held.
- The bar sends the frames it always did, so it works in a video session, with single pictures and against an older host.
- Sound is a switch in the menu at the top right. It shows only while the session has sound, and the choice is kept on the device for all computers. The stream itself goes on: it is small next to the picture, and turning the sound back on is immediate.

## Alternatives considered

- Locking a modifier by a long press: nothing on the screen says so, and it is slow for the common case.
- A whole on-screen keyboard: it covers the picture, and the system's own keyboard is there for letters.
- Letting the user arrange the strip: worth doing when somebody misses a shortcut; these fit without it.
- Asking the host to stop sending sound: the protocol has no message for it, and an older host would go on.

## Consequences

- A held modifier applies to the bar's keys and to text sent from its field, not to clicks.
- A muted session still uses the bandwidth of the sound.

## Verification

- The scenario `TestRemoteDesktopFromPhone` reads the frames the host receives: a locked Shift across two keys and its release, Copy with the host's own modifier, and the keys behind `fn`. A video session with real sound was not part of a scenario; the switch hands its state to `SessionView.Muted`, which nsgo-remote tests.
