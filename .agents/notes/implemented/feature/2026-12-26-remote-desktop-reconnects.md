# Agent Note: The remote desktop connects again by itself

Status: implemented

## Problem

When the connection to the other computer broke, as when a phone changes networks or a laptop wakes up, the remote desktop went black with "ended" and a button. The app itself connects to the computer again without being asked; only the remote desktop had to be started by hand, and it came back on the first display.

## Decision

- A stream that breaks off is resumed. Its last picture stays, faded and with "Reconnecting…" over it, and takes no clicks, since what it shows may be gone.
- A break is told from an end by the reason the client or the daemon gives: no reason, "the connection to the computer was lost" (`client.RemoteDesktopConnectionLost`), and "the viewer stopped answering" (`protocol.RemoteDesktopViewerSilent`), which a phone in standby causes. Every other reason stands: somebody ended the control at the computer, turned the remote desktop off, or a permission is missing.
- While the app itself has no connection the view waits, for as long as that takes. A computer that is connected gets five tries over some 15 seconds, then the view says why it stopped and offers the button again.
- The view goes back to the display it showed, and asks for the privacy screen again if it was on.
- The old picture goes only when the new session has its first one, not when it is connected.
- nsgo-remote's `Session.Picture` gives the last picture of a video session.

## Alternatives considered

- Letting nsgo-remote's `SessionView` connect again: it knows nothing of the app's own connection, which has to be back first, and does not cover single pictures.
- A black view with a spinner: the user loses their place, and cannot read what was on the screen.
- Trying for ever: a computer whose capture fails would be asked without end.

## Consequences

- An older daemon gives the same reasons, so this works against it.
- While the view reconnects the computer's own screens are not covered.
- A session that never got a picture still falls back to single pictures at once, but not while it resumes.

## Verification

- `TestRemoteDesktopVideoResumes` and `TestRemoteDesktopFramesResume` cut the TCP connection between the app and a daemon, find the last picture, let the connection through again and click in the new session; then they end the control at the computer and see that nothing starts again.
