# Agent Note: A wide window lists every Settings page beside the open one

Status: implemented

## Problem

Settings showed a strip with a few pages and hid the other fifteen in groups. Opening one of those took two presses and pushed the page down.

## Decision

A window at least 760 points wide shows all pages in a column, under their groups. The list is built from `state.SettingsSections`, which the search and the palette use as well.

- **Keyboard**: the list is one Tab stop, at the open page. The arrow keys, Home and End move in it, and Return or Space opens a page.
- **Crossing the width**: the page stays mounted, so it keeps its scroll position and what was typed.

## Alternatives considered

- **Show all pages in the strip**: narrow and wide windows would share one navigation. Over twenty names do not fit in one row, and in several they push the page down.

## Consequences

- There are two ways to move between pages, since narrower windows and the phone keep the strip.

## Verification

The scenario `TestKajiSettingsSideList` covers the list, the keyboard and the change of width.
