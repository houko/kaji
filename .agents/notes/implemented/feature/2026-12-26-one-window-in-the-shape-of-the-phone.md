# Agent Note: One window of the computer in the shape of the phone

Status: implemented

## Problem

The remote desktop shows a whole display on the phone. A laptop's screen is about four times as wide as a phone held upright, so text is a quarter of its size, most of the phone stays empty, and every step needs zooming and panning.

## Decision

- A button in the phone's dock gives the window in front on the computer the shape of the phone's screen and streams that window alone. Pressed again, or once the view closes or the connection is lost, the window goes back to where it was.
- `remote_desktop.start.request` carries the size of the client's screen (`fitWidth`, `fitHeight`); `ServerFeatures.RemoteDesktopFit` says that a computer can do it, and the button shows only then. The fitted window lives exactly as long as its stream, so no request can be forgotten that would give it back.
- The window gets twice the phone's points across, at least 640, as far as the display has room between the menu bar and the Dock. An app that keeps its window larger is shown as large as it is.
- The stream follows the window in front. A link that opens the browser brings the browser into the phone's shape and gives the first window its place back. Panels, dialogs and windows under 320 by 240 points are left alone.
- A window that someone at the computer moved or sized meanwhile stays where they put it.
- One stream at a time fits windows. A second device that asks takes over, and the first is told why its view ended.
- Placing windows takes the Accessibility grant that remote input needs already.

## Alternatives considered

- A virtual display in the phone's shape, as alma has it: it needs the private class `CGVirtualDisplay`. macOS often makes such a display the main one, moves windows and the menu bar onto it, and keeps it while the displays sleep; alma needs a process of its own, retries and a watch on the arrangement to live with that. A mistake there takes the desk away from whoever sits at the computer, while a mistake here leaves one window at another size.
- Only cropping the picture to the window as it is: a wide window stays unreadable on a phone held upright.
- The video session, which is smoother: it shows whole displays only. The fitted window is sent as JPEG frames like an attached device.

## Consequences

- A menu or a dialog that reaches past the window is cut off; the whole display is one press away.
- A full-screen window keeps its size. The phone says so and shows the whole display.
- macOS only. Windows and Linux do not advertise it, and the button is not there.
- If the daemon is killed, the window keeps the shape it had.

## Verification

- `TestStreamOfAFittedWindow`, `TestOneFittedWindowAtATime`, `TestStartWithoutAWindowToFit` and `TestFitSize` in `packages/daemon/remotedesktop`.
- `TestFitARealWindow` fits windows of TextEdit and Finder on a Mac and finds both back in their places. It moves real windows, so it runs only with `KAJI_FIT_WINDOW_TEST=1`.
- The scenario `TestRemoteDesktopFitsAWindow` on a phone: the picture gets the phone's shape, a tap lands in the window, the display comes back, and a computer without a window in front says so.
