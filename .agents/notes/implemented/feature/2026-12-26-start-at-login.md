# Agent Note: Kaji can start as the user logs in

Status: implemented

## Problem

The daemon can be installed as a login service, so sessions go on without the app. The app itself had no such setting, and a user who wants it at hand after a restart had to add it to the system's login items by hand.

## Decision

Settings > General has "Start Kaji when you log in", off until the user turns it on.

- **The system is the only one that knows.** The app stores no preference. The switch asks `desktop.LaunchAtLogin` as the page opens and each time the user comes back to the app, since macOS and Windows show the same switch in their own settings and the user may have changed it there.
- **A refusal is said.** macOS keeps an app off that the user turned off in Login Items, and an administrator can forbid it. `desktop.SetLaunchAtLogin` reports no error, so the row asks right after setting it. When the answer is still no, the switch goes back and the row says where to turn it on.
- **Only an app of a computer has it**: not the phone and not the page in a browser, neither on the page nor in the search of the settings.

## Alternatives considered

- **Remember the choice and set it again at each start**: it would fight with the user who turned Kaji off in the system's settings, and show "on" while nothing starts.
- **Start without a window at login**: the window is what the user asked for, and sessions already go on without it through the daemon's service.

## Consequences

- In Flatpak the portal asks the user and answers later. The row shows the refusal until the user returns to the window from that question.
- A development build that runs outside an app bundle cannot register on macOS, so the row says that the system keeps it off.

## Verification

`TestKajiSettingsLaunchAtLogin` turns it on, takes it away behind the app's back, and has the system refuse. `TestPhoneSearchLeavesOutTheComputersOwnSettings` keeps it off the phone. The test tools answer in the system's place (nsgo-dev/nsgo#6273), so no test registers Kaji on the computer that runs it.
