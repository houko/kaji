# Agent Note: A sidebar row says one thing with each mark

Status: implemented

## Problem

Snooze and Done replaced the state on the row of the open workspace, so the state of the session in front of the user could not be seen. The open row, the keyboard's row and rows picked for a bulk action looked alike.

## Decision

- **The actions** show under the pointer, on the keyboard's row and while their menu is open. Everywhere else the state stays.
- **Looks**: a fill means open, a border means the keyboard is here, and a check in place of the state icon means picked. They can be combined.
- **Quiet text** on the open row keeps a contrast of at least 4.5 to 1 in every theme.
- **Titles** of sections and projects are written as they were named.

## Alternatives considered

- **Keep the state and the actions side by side**: nothing would be replaced. A narrow sidebar then has too little room for the title.

## Consequences

- The state icon of a picked row is hidden. The text at its end still says the state.

## Verification

`TestQuietTextIsReadableOnTheOpenRow` checks the contrast, and the scenario `TestKajiSidebarRowReadsRight` the row in each state.
