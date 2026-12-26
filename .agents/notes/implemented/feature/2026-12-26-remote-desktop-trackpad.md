# Agent Note: A phone as the trackpad of a remote desktop

Status: implemented

## Problem

In the remote desktop on a phone every finger was where it touched: a tap clicked under it and a drag scrolled or held the button. The finger covers what it points at, and a button of a computer's screen is a few points wide there, so closing a window or placing the caret took zooming in first. Nothing could be pointed at without a click.

## Decision

- The dock has a third mode, Trackpad. A finger moves the pointer from where it is, faster with a faster finger; a tap clicks where the pointer is, and a second one soon after double-clicks; two fingers tapped right-click; a finger held still drags. Two fingers scroll and zoom as in the other modes, and a zoomed picture follows the pointer.
- The choice between trackpad and touch screen is kept on the device. An attached phone or tablet has no pointer, so the mode is not offered there.
- Only the chosen mode shows its name in the dock, since three names do not fit beside each other on a phone. The scroll mode's icon was a mouse pointer, which is the trackpad's now.
- Video sessions use `Trackpad` of nsgo-remote's view. Single pictures, on Android and the web, read the fingers with `remotePad` and send the inputs the protocol always had, with the place the pointer was brought to.

## Alternatives considered

- Relative moves in the protocol: older daemons do not know them, and an absolute place is right even after a lost message.
- A separate surface below the picture for the finger: it takes half of the screen.
- Trackpad as the default: a tap where one looks is what people try first.

## Consequences

- For a second after the last move the app shows the pointer where it sent it. A person who moves the mouse at the computer in that second sees it jump back on the phone only after that.

## Verification

- `TestRemotePad` for the gestures, the scenario `TestRemoteDesktopFromPhone` for single pictures and `TestRemoteDesktopVideoFromPhone` for video.
