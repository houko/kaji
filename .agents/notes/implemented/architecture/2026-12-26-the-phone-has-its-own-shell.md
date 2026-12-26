# Agent Note: The phone has its own shell over a shared core

Status: implemented

## Problem

People use a phone to look at sessions, answer them, start one and hear from them. The phone layout lived inside `ui/shell` next to the desktop workbench. The state of the computers was a page deep in Settings, and so were notifications. What both layouts say about a host (its state, its readings, why it takes no automatic task) was written inside desktop screens, so a phone screen could only reuse it by importing the desktop or copying it.

## Decision

`internal/ui/mobile` is the phone's shell. It owns the navigation, the Hosts tab, the page of a host and the notifications page. The desktop keeps every tool it has.

- **The phone has four tabs**: Control, Spaces, Hosts and Team. Control opens notifications from its bell, and says above the sessions when a host runs short of something.
- **Only `ui/shell` imports `ui/mobile`**, because it picks the layout for the window's width. `ui/hostview` holds what both layouts say about a host and imports neither. `TestImportBoundaries` in `ui/mobile` enforces both rules.
- **State goes to `internal/state`, words and thresholds to `ui/hostview`, phone controls to `ui/phone`.** A screen never decides itself when a reading is high: `hostview.Reading.Level` does.
- **The older `phone_*.go` screens stay in `ui/screens`, `ui/sidebar` and `ui/workspace`.** They share private code with their desktop counterparts. `ui/mobile` puts them together.
- **Whoever shows readings calls `Nodes.Watch`.** Hosts are asked while a watcher is shown and the app is in front. Tabs stay mounted when they are hidden, so mounting must never start the polling. After a pause of more than 5 seconds the charts start again, because a line across the gap would show readings nobody took.
- **A webhook added on the phone gets the events chosen on that phone**, with notifications on. Its token is a whole UUID, made once per opened form, so that a retry replaces the entry instead of adding a second one.
- **A list that could not be read says so.** It never shows as empty.

## Alternatives considered

- **A separate mobile app module**: a smaller binary and no desktop code on a phone. Both would need the same state, protocol and locale packages, and one window changes between the layouts when it is resized, on a tablet or a desktop.
- **Move all `phone_*.go` files into `ui/mobile`**: one place for everything on the phone. The composer, the conversation and the diff would have to export most of what they share with the desktop, which widens the API without changing what anybody sees.
- **Hosts inside Control**: three tabs. Load is what people look at between approvals, and the session list pushes it off the screen.
- **Remote push to the device itself**: the right end state. NSGo has no APNs or FCM registration yet, so a token could not be obtained. The host's push to webhook addresses exists and works while Kaji is closed.

## Consequences

- A new phone screen has one home, and a word about a host changes in both layouts at once.
- A phone gets notifications of its own only while Kaji runs on it. The page says that webhook addresses also get events when it is closed.
- Settings > Hosts on the desktop stops asking hosts while the window is in the background, and its charts start again afterwards.
- Phone screens still live in four packages. The import test keeps the shell apart, not every screen.
- `kaji push` makes webhook tokens of eight characters as before.

## Verification

`TestKajiMobileHostsTab`, `TestKajiMobileHostSwitch` and `TestKajiMobileNotify` drive the screens against a real daemon. The web build was compared with the previous one at 1440 × 900 and looked at on 390 and 320 points in both appearances and in English, Japanese and Chinese. It was not run on an iOS or Android device.
