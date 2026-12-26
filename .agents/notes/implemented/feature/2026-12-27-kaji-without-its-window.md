# Agent Note: Closing the window leaves Kaji running

Status: implemented

## Problem

Closing the main window ended the app, also on macOS. With it went the notifications, the quick task panel, the pet and the browser the agents use, while the tray menu offered "Show Kaji", which could never have anything to do.

## Decision

`keepWithoutWindow` (`ui/shell/without_window.go`) cancels the close of the main window and hides it as long as the user has a way back: always on macOS, where the Dock has one, and on Windows and Linux while `Tray.Visible` says that the desktop shows the icon. Without that the close ends the app as before.

- **Way back**: the Dock, a second launch, "Show Kaji", every menu item that shows something in the window, a link, an opened folder, a press on a notification and the pet show the window again (`bringBack`). So does the question the quit guard asks, which nobody would see otherwise.
- **The tray icon goes away** while the window is hidden: the window comes back after ten seconds. The wait covers a desktop that is still starting and a panel that restarts.
- **Start at login**: a setting below "Start Kaji when you log in", off by default, hides the window before it first shows. A start by the user always shows it.
- **More windows** close for good, as before.

## Alternatives considered

- **`desktop.SetShutdownMode` and a new window on return**: NSGo can keep an app without windows. The app state, the tray, the panels and the listeners all belong to the main window's scope, so every one of them would have to move to the app's own scope, and the window would come back without its place, drafts and scroll positions.
- **A setting for what closing does**: nobody asked for one, and macOS apps have none. Quitting is one key or one tray item away.

## Consequences

- On Windows and Linux with a tray, closing the window no longer ends Kaji. The tray menu and `mod+q` do.
- A hidden window reports the lifecycle `background`, so the daemon treats the device as one nobody looks at and sends it notifications, as with a minimized window.
- A window closed in full screen on macOS leaves full screen first, which needs the repair of https://github.com/nsgo-dev/nsgo/issues/6456.

## Verification

The scenario `TestKajiWithoutWindow` covers all of it on the three systems without a real window server, `TestKajiSettingsLaunchAtLogin` the setting.
