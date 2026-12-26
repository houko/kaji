# Agent Note: Recent pages under the browser's address

Status: implemented

## Problem

The browser had no memory: an address had to be typed in full each time, also the one of a page that was open an hour ago in another workspace.

## Decision

- The address offers up to eight recent pages while the person is in it: the last ones at first, and as they type those whose address starts with it before those that have it elsewhere in the address or the title.
- The down and up keys go through the list, Return opens the chosen page or else what was typed, Escape closes it and brings the page's address back. Shift+Delete or the × of a row forgets a page.
- A page counts once it has loaded. The tabs of sessions, and a tab a session works in at that moment, are left out: the list is where the user went.
- 300 pages are kept, on this device only, without a user name or password that stood in the address.
- Each profile sees its own pages, and they are deleted with it.

## Alternatives considered

- NSGo's `Combobox`: it holds one of its items, while an address may be anything. Its `Suggest` waits for a trigger such as `@`.
- Asking a search engine for suggestions: it would send what is typed to a third party.

## Consequences

- Signing out of a profile deletes its cookies and site data as before, and leaves its recent pages.
- The phone has the same list with taller rows.

## Verification

- `TestRecentPagesAreWhereTheUserWent` in `apps/kaji/internal/state`.
- `TestTheAddressOffersRecentPages` in `apps/kaji/internal/ui/workspace`, for the desktop pane and the phone page.
