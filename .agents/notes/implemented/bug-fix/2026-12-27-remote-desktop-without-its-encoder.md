# Agent Note: The remote desktop goes on when the video encoder fails

Status: implemented

## Problem

A computer offers video only when an encoder opened in a probe. One that opened there can still fail later: the graphics driver has no free session, or refuses the size of the screen. The session was connected by then, so the app took it for a real end: "Disconnected" with the encoder's own text, and "Reconnect" ran into the same.

## Decision

- The command that serves a session names this end with a reason of its own, `protocol.RemoteDesktopNoEncoder`, from nsgo-remote's `server.ErrEncoder`.
- The app goes on with single pictures, which need no encoder, as it does when a session does not start at all. It tries video again on the next connection to the computer.
- An older app shows the reason, which is a plain sentence. An older computer sends the encoder's text as before.

## Alternatives considered

- Trying the next codec both ends know: that has to change nsgo-remote's protocol (nsgo-dev/nsgo-remote#97), and does not help a computer with one codec.
- Falling back on every end the app does not know: a person who ends the control at the computer would see it go on.

## Consequences

- Sound, the clipboard and files belong to the video session and are not there with single pictures.

## Verification

- `TestRemoteDesktopEncoderFails` connects a video session whose encoder then does not open, sees single pictures without a second try, and moves the pointer on them.
- The scenarios with a real encoder are skipped where H.264 does not open at the size they use.
