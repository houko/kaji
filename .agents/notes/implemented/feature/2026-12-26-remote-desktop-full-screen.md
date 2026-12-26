# Agent Note: The remote desktop on a phone's whole screen

Status: implemented

## Problem

On a phone the remote desktop shares the screen with a top bar and a dock that floats over the picture. Held sideways, the bar takes a sixth of the height from a picture that is limited by its height.

## Decision

- A button in the dock leaves the screen to the picture: the top bar, the dock and the key bar go, the margins too, and the system's status bar and home indicator hide.
- A faint button in the corner, or the system's way back, brings the bars back. The way back closes the remote desktop only when the bars are there.
- The picture's view stays the same one, so the session goes on.
- A closed remote desktop opens with its bars again.

## Alternatives considered

- Hiding the bars after a while, as a video player does: a tap has to bring them back, but every tap here is a click at the computer.
- An edge swipe to bring them back: the edges belong to the system's own gestures and to the picture.

## Consequences

- The corner button covers a small part of the picture; a zoomed picture can be moved from under it.
- On a computer the window's own full screen does the same, so the button is a phone's and a tablet's.

## Verification

- `TestRemoteDesktopFromPhone`: the picture takes the whole height and gives it back on the same stream.
