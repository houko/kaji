# Agent Note: A page that cannot load says why

Status: implemented

## Problem

The browser took no notice of a load that failed. The person saw the page before or an empty one, and a session that opened an address waited ten seconds and was then told that it had worked, so it went on with the wrong page.

## Decision

- **The tab keeps the reason** (`BrowserTab.Failed`), in the words of the system, and the address that failed. It stands over the web view with one button to try again, on the desktop and on phones. Reload does the same while a page has failed.
- **The next load takes it away**, also one that the page or a session starts.
- **A session hears of it at once**: navigating, reloading and going back answer `browser_load_failed` with the address and the reason. A snapshot or a wait on such a tab answers the same, since the web view may still hold the page before.
- **A page whose process ended** is loaded again once by the web view itself. Only when it ends again before a page loaded does the tab say so.

## Alternatives considered

- **An error page inside the web view**, as browsers have: it would enter the history, and a session would read it as the page's text.
- **Leave a page that broke off halfway in view**: the web view does not say how much of it arrived, and a part taken for the whole is what this change is about.

## Consequences

- A page that is slow but does not fail still answers as opened after ten seconds, as before.
- An answer such as 404 is a page like any other and shows as the server wrote it.
- An older daemon passes the new error on with its message, so nothing has to be updated together.

## Verification

`browser_failure_test.go` in `internal/state` covers the reason, the address kept, trying again and the ended process. `TestAPageThatCannotBeLoadedSaysWhy` covers the notice in the browser.
