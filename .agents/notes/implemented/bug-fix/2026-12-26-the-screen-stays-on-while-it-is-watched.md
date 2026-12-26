# Agent Note: The screen stays on while it is watched

Status: implemented

## Problem

A click or a key that arrives over remote desktop resets the idle time of the computer, but looking does not. Someone who read a page on the phone saw the picture fade after a few minutes, on battery after two, and then the lock screen of the computer. The keep-awake setting does not help: it holds off sleep, not the display, and it follows working sessions.

## Decision

The daemon has a second `power.Holder` for the display. `screenWatchedChanged` in `packages/daemon/server/remote_desktop.go` gives it one lease while `remotedesktop.Service.ScreenWatched` says that a client sees the computer's own screen, as pictures or as video, or that a session operates it.

- **It works with keep awake turned off.** That setting is about sleep for unattended work. Here a person looks at the screen, as with a film.
- **A phone or tablet attached to the computer does not count.** Its picture does not need the computer's display.
- **The display is released 30 seconds after the last one left**, the delay the holder has already, so a phone that loses its connection for a moment does not find a locked computer.
- **macOS** runs `caffeinate -d -i -u -w <pid>`. `-u` turns on a display that is off when the client connects. **Windows** adds `ES_DISPLAY_REQUIRED` to the thread's execution state. **Linux** asks the desktop with `org.freedesktop.ScreenSaver.Inhibit` over D-Bus, which GNOME, KDE Plasma, Xfce and Cinnamon answer, and the inhibitor ends with the connection.
- **The stream does not wait for it.** A desktop that does not answer within five seconds is tried again later, and diagnostics show the error.

`github.com/godbus/dbus/v5` was in the module already for other libraries and is now used directly.

## Alternatives considered

- **Send a harmless input now and then**: it needs the input permission, which someone who only watches may not have given, and it moves the pointer or presses a key in the user's session.
- **`systemd-inhibit --what=idle` on Linux**: logind only holds off its own idle action. The desktops blank and lock the screen by their own clocks.

## Consequences

- A screen that is locked already stays locked, and a user who locks the computer by hand is not overruled.
- Windows still starts a screen saver that asks for a password.
- A Linux desktop without the screen saver service, such as a bare window manager, still blanks the screen.

## Verification

`TestScreenStaysOnWhileItIsWatched` has two clients watch and leave with keep awake off. `TestDeviceStream` and `TestStopAllTellsClientsAndStopClientIsQuiet` cover what counts as watching. `TestDisplayAssertionKeepsTheDisplayOn` reads the assertion back from macOS, and `TestDisplayAssertionInhibitsTheScreenSaver` runs against a real D-Bus daemon with a stand-in for the desktop. The Windows part is compiled, not run.
