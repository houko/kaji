# Agent Note: Simulators start from the remote desktop

Status: implemented

## Problem

A running [iOS simulator](2026-12-26-ios-simulators-are-displays.md) or [Android emulator](2026-12-26-attached-devices-are-displays.md) is a display of the remote desktop, but somebody had to start it first with Xcode, Android Studio or a command. From a phone, or on a Mac reached only over SSH, that meant a terminal.

## Decision

The remote view has a menu of the simulators installed on the host. A press shows one and starts it first when it is off; the button of a running one shuts it down. `kaji simulator ls`, `start` and `stop` do the same.

- **Only on a press**: nothing starts or shuts down a simulator by itself, neither when the view opens nor when it closes.
- **Not somebody else's without a word**: the daemon remembers what it started. Shutting down any other is refused until the client confirms it, which the app asks for in a dialog and the command takes as `--foreign`. The rule is in the daemon, so a client that forgets to ask cannot break it.
- **The switch of the remote desktop counts**: these requests run programs on the host, so they are refused while the remote desktop is off, and changing something needs the right to manage the daemon.
- **No windows**: `simctl boot` opens none, and the emulator starts with `-no-window` and `-no-audio`. The picture is in the remote view.
- **The answer comes at once**: an emulator takes minutes on a busy computer. The list says what is under way and why something failed, and the app and the command look again until it is done.
- **An emulator outlives the daemon**: it runs in a session of its own and writes to a file, so an update of Kaji does not end it.
- **`gopkg.in/ini.v1`** reads the files that describe the virtual devices. It was in the module graph already.

## Alternatives considered

- **alma's way for Android**: it finds running emulators through their discovery files and talks gRPC to them. `adb` answers the same questions through the emulator's console, and Kaji uses it for the picture and the input anyway.
- **Killing an emulator that does not close**: it would lose the snapshot it is writing. The list says that it did not shut down instead.
- **Remembering across a restart of the daemon what it started**: a simulator could have been shut down and started by somebody else meanwhile. After a restart Kaji asks once more.

## Consequences

- A simulator that was started here and is still running after the daemon restarted counts as somebody else's.
- Watches, TVs and virtual devices without a `config.ini` are not listed.
- An emulator that has no picture after four minutes is ended, because nobody could see that it still runs.

## Verification

`packages/daemon/devices` tests the lists, starting, shutting down, refusals and failures against a fake Xcode, a fake `adb` and virtual devices in a temporary folder, `packages/daemon/server` the requests and the switch, `apps/cli` the commands, and `TestRemoteDesktopStartsSimulators` the menu and the dialog.
