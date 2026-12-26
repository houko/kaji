# Agent Note: Covering a Mac's own screens during remote control

Status: implemented

## Problem

While somebody controls their Mac from another device, everybody in front of it can watch. Turning the display off ends the picture for the remote side too.

## Decision

- "Hide the screen at the computer" in the menu at the top right asks the host to cover its displays. nsgo-remote's privacy screen does it: black windows that captures leave out, shown only once a capture proves that it does. It is off each time the remote desktop opens.
- Holding Esc at the Mac takes the cover off for everybody, also while the process is busy.
- The cover belongs to the process that runs the video session (`kaji _remote-video`), not to the daemon. When that process cannot take the cover off within three seconds, since its main thread no longer answers, it ends itself. Its windows go with it, and agents and terminals go on.
- Each session has a process and so a cover of its own. The screens stay dark until the last session that asked for it ends.

## Alternatives considered

- Leaving a stuck cover to the user: the only way out would be a forced restart, for somebody who may not know why the screen is black.
- Covering the screens from the daemon, once for all sessions: a daemon that runs as a service may have no windows, and it would have to end itself to take a stuck cover off.
- Watching the process from the daemon and killing it: the daemon cannot see whether a window is still there.

## Consequences

- macOS only. On other systems the host answers that it has no cover, and the view says so.
- A stuck main thread ends the remote desktop session along with the cover.
- A capture leaves out only the cover of its own process. While one device has the screens covered, a second device that controls the same Mac sees them black.

## Verification

- nsgo-remote's tests on a fake desk, among them one whose windows do not close, and on a Mac with a small window whose process has to end itself.
- Not tried on real displays: a cover over whole screens, a second display, a real lock and unlock, and a stuck main thread under a full cover.
