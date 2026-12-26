# Agent Note: Settings ask before removing and say how it went

Status: implemented

## Problem

One click on a trash icon forgot a computer, and one click revoked a device's access. Neither can be undone from the page: the credential is gone. Four removals in Settings dropped the daemon's error, so a refused one looked like a click that did nothing. The provider dialog wrote the result of an update into the same red line as its errors, and an old error stayed while the next action ran.

## Decision

`settingsAsk` (`settings_ask.go`) is one alert dialog per list, driven by a signal that holds the question. The page puts it beside the list. In the row it would go with the row whenever the list loads again.

The question names what goes. The text under it says what the person would have to do to get it back, so a computer that was never paired, such as one reached over SSH, is not said to need pairing.

The provider dialog keeps the last error and the last success apart. `begin` clears both, and the service forms get `report`, which does too.

Engines a daemon reports by an internal name are shown by the name people know. One this app does not know is shown as the daemon calls it.

## Alternatives considered

- **Undo in a toast instead of a question**: faster for someone who meant it. A revoked session is cut at once and the credential deleted, so undo would have to delay the revocation, which is the wrong default for access.
- **Ask for every trash icon in Settings**: hub hosts, push devices and profiles can be entered again from what is on the page. Those say their error now but do not ask.

## Consequences

- A removal in Settings that cannot be reversed uses `settingsAsk`.
- A wide field, such as an address, goes in `FormRow.Below`. A row with only that also shows "—" while the host's settings are unknown.

## Verification

`TestKajiSettingsSayWhatHappened` cancels and confirms both questions, has a daemon refuse a removal, and compares the color of a failed and a finished update.
