# Agent Note: The phone has its own shell over a shared core

Status: implemented

## Problem

People use a phone to look at sessions, answer them, start one and hear from them. The phone layout lived inside `ui/shell` next to the desktop workbench. The state of the computers was a page deep in Settings, and so were notifications. What both layouts say about a host (its state, its readings, why it takes no automatic task) was written inside desktop screens, so a phone screen could only reuse it by importing the desktop or copying it.

## Decision

`internal/ui/shell` chooses the layout. Phones and tablets keep the compact layout in landscape. Desktop windows use it below 600 points once they have a positive width. Both layouts use the same app state.

- **The phone has four tabs**: Control, Spaces, Hosts and Team. Control opens notifications from its bell, and says above the sessions when a host runs short of something.
- **Only `ui/shell` assembles the two layouts.** The phone shell routes to `ui/mobile/pages`, `ui/mobile/spaces` and `ui/mobile/thread`. The desktop opens `ui/desktop/screens`, `ui/desktop/sidebar` and `ui/desktop/workspace`. Cross-layout tests can exercise both presentations.
- **State goes to `internal/state`, words and thresholds to `ui/hostview`, phone controls to `ui/phone`.** A screen never decides itself when a reading is high: `hostview.Reading.Level` does.
- **Keep a single owner for each form and action.** The feature packages in `ui/screens`, `ui/sidebar`, `ui/workspace` and `ui/modals` expose shared controllers, views and data. Phone-specific presenters in `ui/phone/orders`, `ui/phone/preferences`, `ui/phone/review` and `ui/phone/sheets` consume those models. Compact navigation and phone sheets are separate decisions. A narrow desktop window still uses a desktop dialog where the device determines presentation.
- **Whoever shows readings calls `Nodes.Watch`.** Hosts are asked while a watcher is shown and the app is in front. Tabs stay mounted when they are hidden, so mounting must never start the polling. After a pause of more than 5 seconds the charts start again, because a line across the gap would show readings nobody took.
- **A webhook added on the phone gets the events chosen on that phone**, with notifications on. Its token is a whole UUID, made once per opened form, so that a retry replaces the entry instead of adding a second one.
- **A list that could not be read says so.** It never shows as empty.

## Alternatives considered

- **A separate mobile app module**: a smaller binary and no desktop code on a phone. Both would need the same state, protocol and locale packages, and one window changes between the layouts when it is resized, on a tablet or a desktop.
- **Copy private helpers into each layout** would let the same edit, submission or host check produce different results depending on which layout was open.
- **Hosts inside Control**: three tabs. Load is what people look at between approvals, and the session list pushes it off the screen.
- **Remote push to the device itself**: the right end state. NSGo has no APNs or FCM registration yet, so a token could not be obtained. The host's push to webhook addresses exists and works while Kaji is closed.

## Consequences

- A new phone screen has one home, and a word about a host changes in both layouts at once.
- A phone gets notifications of its own only while Kaji runs on it. The page says that webhook addresses also get events when it is closed.
- Settings > Hosts on the desktop stops asking hosts while the window is in the background, and its charts start again afterwards.
- The package split exposes more Go names inside the app. A change to a shared form or controller needs tests for both consumers. `TestImportBoundaries` checks all platform files, including files excluded from the current build.
- `kaji push` makes webhook tokens of eight characters as before.

## Verification

`TestCompactLayout` checks rotation, the width threshold and the initial unmeasured desktop window. `TestOfficeSurvivesANarrowWindow` exercises a layout transition. `TestKajiMobileHostsTab`, `TestKajiMobileHostSwitch` and `TestKajiMobileNotify` drive the screens against a real daemon.
