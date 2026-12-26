# Agent Note: The keys of a browser

Status: implemented

## Problem

The browser had no key for its address or for loading a page again, and its tabs were named after the host, so several pages of one local server looked alike.

## Decision

- `browser.address` (mod+l) puts the keyboard into the address with all of it selected, and `browser.reload` (mod+r) loads the shown page again. Both can be rebound, and are bound only while the browser is on screen, in the main view or beside it.
- While a terminal has the keyboard they stay with the terminal, as every shortcut it uses does, so Control+L and Control+R reach a shell on Linux and Windows.
- A tab shows the title of its page, cut at a width, and the host until there is one. The address bar has the full address.

## Alternatives considered

- Keys for finding in a page and for its zoom: NSGo's web view offers neither, and they belong there and not in scripts run in the page.

## Consequences

- On Linux and Windows Control+R no longer reaches a page that takes it itself, as in any browser.
- Two pages with one title need the address bar to be told apart.

## Verification

- `TestTheBrowserTakesTheKeysOfABrowser` in `apps/kaji/internal/ui/workspace`.
