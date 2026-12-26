# Agent Note: Pages nobody looks at rest

Status: implemented

## Problem

Going from the browser to another pane ended every page: a form half filled in, a place in a long page and a sign-in in progress were gone on the way back. While the browser did show, the opposite held: each tab of every workspace had a running page, and each of those is a process of its own with hundreds of megabytes.

## Decision

- A page runs while its tab is on screen, a session works in it or it still delivers a file. Of the others the three seen last go on, for up to 20 minutes, also under another pane.
- Then its web view goes. The tab keeps its address and title, and loads the address it had got to when it is shown again.
- A page that plays sound, or holds text the user typed into it, is asked first and stays another 20 minutes. One that does not answer within three seconds goes.
- A command of a session wakes the tab it is for, and waits for the page to load before it looks at it. References to elements of the page before are stale then, and the answer says so.
- The browser of a workspace opens its first tab only once it is looked at, as the pane may now be there unseen while the user goes through workspaces.

## Alternatives considered

- Keep every page: memory grows with each tab of each workspace until it is closed.
- Keep the pages by the memory they use: no web view NSGo wraps says how much that is.
- A mark on the tabs that rest: nothing follows from it for the user, whose press loads the page either way.

## Consequences

- Sound goes on when the user leaves the pane, as in a browser. It ended with the page before.
- Leaving the workspace view as a whole, as for Home, still ends the pages.
- On a phone the browser is a page of its own, and ends with it as before.

## Verification

- `TestUnseenPagesRest` and `TestAPageGoesOnWhereItWas` in `apps/kaji/internal/state`.
- The scenario `TestKajiBrowserConsole` goes to the conversation and back, and finds the same web view.
