# Agent Note: The app takes its own screenshot

Status: implemented

## Problem

An agent that changes Kaji's interface has to see it. `kaji ui screenshot` ran macOS's `screencapture` in the shell that called it, which needs that shell to belong to a desktop session and to have the Screen Recording permission. Over SSH it has neither, so the user was asked to look instead.

## Decision

- The desktop app takes the picture of its own window with NSGo's `Scope.Capture`. An app needs no permission for its own window, and the window is drawn from its layers when it is not on the screen.
- The request goes from the CLI to the daemon (`ui.capture.request`), from there to the app (`ui.capture.execute.request`) and back the same way. The app registers with `ui.host.register.request` after it connected. `ServerFeatures.UICapture` advertises all of it.
- Only an app on the daemon's own computer can register: the app offers its window only to its local host, and the daemon refuses a registration that did not arrive over loopback. A picture needs `daemon.manage`, as the remote desktop does, because it shows whatever the user has open.
- `--view` names views by what they are for and not by the app's internal destinations: `swarm` is the fleet, where the workers of a swarm are lanes, and `status` is the state of the computers in Settings. The app turns to the view, waits 1.5 seconds or what `--wait` says, takes the picture and goes back. `sessions` needs an open session, since the window would show Home without one. It stays where it is when the user went somewhere else meanwhile, and Back never leads to the visit.
- `--region` is cut by the app out of the full resolution, in the points `kaji ui tree` prints. This is how a reader zooms in: models scale a whole window down until its text is illegible.
- A PNG is at most 5 MiB, since its base64 has to stay below the 8 MiB a connection may hold (`MaxOutboundBufferBytes`). A larger picture is made smaller, and the output says so.
- After each picture the window shows the notice other `kaji ui` commands show. The next picture first removes it.
- `--window` keeps macOS's own capture, for panels such as the desktop pet, which are windows of their own.

## Alternatives considered

- A LaunchAgent that runs `screencapture` in the desktop session: it needs the Screen Recording permission, which only the user can give, and gives it for the whole screen.
- Reusing the browser host messages, which already carry pictures from the app: their broker routes by tabs and sessions, and any client that may write in a workspace can use them.
- The app writing the file itself, as both are on one computer: a daemon could then have the app write anywhere the user can, and `--host` would leave the file on the other computer.
- Rendering the view in a second, hidden window: the user's window would not move, but the picture would be of another state than the one the user sees.

## Consequences

- `kaji ui screenshot` without `--window` needs an app and a daemon of this version. It no longer needs macOS.
- `--view` is visible to a user who is at the computer, for about two seconds.
- A window that is off the screen is drawn from its layers, which leaves out Metal content, videos, web pages and blur.
- The studio starts with a loading screen that a busy computer shows for longer than the ten seconds `--wait` allows.
- A compact window has no `--view`, because it navigates by pages of its own.

## Verification

- `TestUICapture`, `TestUICaptureWithoutAnAnswer` and `TestUICaptureOnlyFromTheAppAsked` in `packages/daemon/server`.
- `TestCLIScreenshotAsksTheDesktopApp` in `apps/cli`, `TestPickApp` in `apps/cli/internal/uicmd`, and `TestCut` in `apps/kaji/internal/windowshot`.
- The scenario `TestKajiUIScreenshot` runs the whole way with the app. On a macOS target (`nsgo test -target macos`) the pictures are of the real window. With the screen locked and the computer busy, one such run took every picture and a later one waited ten seconds for one that never came. The app has since asked a second time after five seconds; no native run has shown yet that this helps.
