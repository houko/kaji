# Agent Note: A picture of the front window by a key

Status: implemented

## Problem

To ask about something in another app, a user had to take a picture of it with the system's keys, find the file and drag or paste it into the composer. The quick task already has a key that works in every app, but it carries only text.

## Decision

- `composer.window-picture` is a second system-wide shortcut (`ScopeSystem`). It has no key until the user records one, so nothing is registered and no picture can be taken before.
- Its key takes the front window of the app in front, brings Kaji forward and puts the picture into the composer the user would write in next: Home's while Home is shown or no workspace is open, else that of the open workspace. It is never sent by itself, and it can be marked up or removed like any picture.
- When Kaji itself is in front, as when the action is run from the command palette, the window behind it is meant.
- The Screen Recording permission is asked for when the key is pressed, not when it is recorded. After a refusal a notice says what is missing, and its button opens NSGo's guide through System Settings.
- `internal/windowshot` lists the windows with CoreGraphics and leaves the capture to macOS's `screencapture`, as `kaji ui screenshot --window` does. A window that keeps itself out of pictures, as a password manager's, is refused and not replaced by the one behind it.
- macOS only. Elsewhere the action is not listed.

## Alternatives considered

- Reading the window's text through the accessibility API as well: it needs a second, much broader permission.
- The whole screen: it shows more than the user pointed at.
- A panel over the other app with the picture, like the quick task: the conversation the picture belongs to would not be visible.

## Consequences

- macOS tells an app of a newly given Screen Recording permission only after it starts again, which the notice says.
- The quick task and this action share `systemKey`, and `ShellUIState.SystemKeys` holds more than one registration.
- The picture is uploaded to the workspace like a pasted one, under a name with the app and the time.

## Verification

- `TestPick`, `TestFileName` and `TestWindows` in `apps/kaji/internal/windowshot`.
- The scenario `TestKajiWindowPicture` records the key, refuses and gives the permission, and finds the picture in the composer with nothing sent. The capture itself is answered by the test: a test machine has no other app's window to show.
