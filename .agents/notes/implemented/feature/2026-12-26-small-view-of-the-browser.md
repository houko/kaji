# Agent Note: A small view of the page a session works in

Status: implemented

## Problem

A session's browser command needs a running page, and a page only ran while the Browser pane showed. So the first command took the user from the conversation to the browser. Going back to read ended the page, and the next command brought the browser up again, at a page that had begun anew.

## Decision

- **The pages keep running under the conversation while a session uses them.** `BrowserState` notes the tab a session works in until its turn ends (`noteUse`, `followUses`). Meanwhile the main pane keeps the browser mounted, hidden and at full size (`browserSwitch`), and a command no longer changes what is on screen.
- **A small view shows the page in the corner of the conversation** (`browserMini`), in the main view and in the split. It takes a picture of the page every second with NSGo's `Ref.Snapshot`, and none while the window is hidden, minimized or covered. A press opens the Browser pane at that tab, with the page as the session left it. Its close button puts it away until the session's next turn.
- It shows only over the conversation of the session that uses the page, and not beside the Browser pane.
- A screenshot for a session no longer brings the browser up on macOS, where WebKit renders a page that is not on screen.

## Alternatives considered

- **A panel of its own above all apps**: it covers other apps' windows for something the user reads about in Kaji.
- **The live page in the small view**: a web view cannot move to another place in the tree without loading its page again, and a page laid out at that size is another page to the session.
- **Keep the pages of every session for good**: each costs a web process. After the turn they rest like every page nobody looks at (see [pages nobody looks at rest](2026-12-26-pages-nobody-looks-at-rest.md)).

## Consequences

- Clicks and keys of a session reach a page that is not on screen as script events, as they did for every background tab. A page that insists on real input needs the Browser pane open.
- On Windows only a page on screen can be drawn, so there the small view has the page's title without a picture, and a screenshot for a session still brings the browser up. On Linux a screenshot does so too.
- On Home and other pages without a workspace on screen, and on phones, a command brings the browser up as before.

## Verification

- `TestBrowserFollowsTheTurnOfASession` and `TestACommandLeavesTheConversationOnScreen` in `apps/kaji/internal/state`.
- The scenario `TestKajiBrowserMiniView` has a session open and fill a page under its conversation. In a real window it also checks that the page still holds what was typed after the browser opened.
