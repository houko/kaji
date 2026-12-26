# Agent Note: Attached phones and emulators are displays of the remote desktop

Status: implemented

## Problem

Whoever builds a mobile app with Kaji on another computer could not see the emulator or test phone attached to that computer. Remote desktop shows an emulator only when its window is open and the host has the screen grants, and a USB phone not at all. Sessions had no way to look at the app they had just installed.

## Decision

Every Android device and emulator that `adb` reaches on the daemon's computer is one more `RemoteDisplay`, with an ID from 1000 on and a name. The display menu of the remote desktop lists it, and the `computer_*` tools take its ID as they take any display's.

- **One path**: the stream, its pacing, the stop button, the notice on the host and both switches (remote desktop, computer use) already existed and apply unchanged. The grants for the computer's own screen are not asked for, so this also works on a server without a screen.
- **`packages/daemon/devices` runs the `adb` binary**: found on the `PATH` or in the SDK's usual places. Without `adb` there are no devices.
- **Raw `screencap`**: it is RGBA already, which saves a PNG encoder on the phone and a decoder here. The daemon scales it and sends only what changed.
- **Whole gestures**: Android's `input` command takes a gesture at once, so a drag is sent when the finger lifts, with the time it took. Scrolls that wait behind a slow one are added up.
- **Keys a phone needs**: a right click holds the finger down, escape goes back and home opens the home screen.

## Alternatives considered

- **A view and protocol of its own**, as alma has: its simulator pane has a frame and buttons, but every client and tool would need a second set of messages for the same picture and input.
- **The emulator's gRPC interface**: faster and it takes live drags, but only for emulators, while `adb` covers phones too.
- **scrcpy's server on the device**: smooth video, but it means shipping and updating a Java program that runs on the user's phone, and a video decoder in the daemon.
- **`input motionevent` for live drags**: each event starts a process on the device, so a fling arrives with the wrong speed.

## Consequences

- The picture is as fast as `screencap`: several frames a second on an emulator, about two on an older phone over USB 2.
- `adb` types plain ASCII only, so other text is refused with a message.
- Listing the devices starts adb's own server when it does not run yet. This happens only when someone opens the remote desktop or its settings, or a session uses the computer tools.
- iOS simulators need Xcode's private frameworks; [their own note](2026-12-26-ios-simulators-are-displays.md) covers them.

## Verification

`packages/daemon/devices` tests the list, the picture format and every input against a fake `adb`. `TestDeviceStream` and `TestSessionOnDevice` cover grants, order, rotation and a device that is unplugged. `TestRemoteDesktopShowsDevice` operates a phone from the app. On an Android 14 device over `adb`, a drag opened the app drawer, `it's $5 %s` arrived as typed, select all and delete cleared it, and a 1080x2340 capture took 0.13 to 0.2 seconds.
