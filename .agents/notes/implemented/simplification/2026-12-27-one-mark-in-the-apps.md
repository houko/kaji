# Agent Note: One mark in the apps

Status: implemented

## Problem

Kaji had two marks. macOS, iOS, Android and the web app wore the wing, while the Windows and Linux app icons, every dev build, the tray, the marks inside the app and the "Classic" Dock icon still showed the older K with half a ship's helm. The same app looked like two products, on phones as well: the icon on the Home Screen was not the mark on the first page.

## Decision

- The wing of `apps/kaji/assets/wings` is the only mark of the phone and desktop apps. The helm's sources and bitmaps are deleted.
- Windows and Linux use `ice.svg` as macOS does, on its inset rounded tile.
- Inside the app the wing has no tile. It takes the colors of `ice.svg` on light surfaces and of `midnight.svg` on dark ones, whose stem is white. The tray's template image has the shapes and opacities of `ice-android-mono.svg`.
- Dev builds wear the wing in the colors of `sunset.svg`, so they still differ from a release at a glance.
- The Dock icon "Classic" is gone. `appicon.Name` answers a stored `classic` with the default, so nothing is migrated.

## Alternatives considered

- Keeping "Classic" as a choice: some may like it, but it is the old mark, and it would keep that mark in the app.
- The release icon for dev builds too: one icon less to keep, but a dev build beside a release could not be told apart.

## Consequences

- Whoever chose "Classic" sees the ice icon after the update.
- On macOS a running dev build shows the chosen Dock icon, as before; the warm icon shows while it is not running.
- The website in `apps/site` keeps the helm in its header, favicon and preview picture. It is not part of the apps.

## Verification

- `TestChoices` in `apps/kaji/internal/appicon` covers a stored `classic`.
- `TestKajiBrandMark` shows the marks inside the app in both appearances.
