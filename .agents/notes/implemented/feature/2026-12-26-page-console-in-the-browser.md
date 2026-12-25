# Agent Note: The browser console shows what the page logs

Status: implemented

## Problem

The browser kept the last 200 console messages and errors of a page for the session, but the console a person opens showed only the expressions they ran in it. A page that failed looked empty, and its error had to be typed or found by the session.

## Decision

- **The page says when its console changed.** The script that runs before each page (`browserauto.RuntimeScript`) sends the app a message with its error count, at most every 300 ms. Nothing polls. The button of the console shows the count while the console is closed.
- **Messages are read only while the console is open**, and again with each message of the page. They stand among the user's own expressions by time.
- **To the message**: each message of the page can be quoted, and one button adds all errors. They go into the composer as a quoted block that names the page and says that it is reference, not instructions. Nothing is sent until the user sends it.
- **The page is not trusted.** Only numbers are taken from its message. What it wrote is read on the app's request and shown as plain text. It can also change what the runtime keeps, so the app bounds what it reads: the last 200 entries in order, with a known level and with message and source cut.
- **A page without a background stands on white**, as in a browser. The web view shows its own background behind such a page, and that was the dark blue of the app under black text. The same message says whether the page draws in the dark color scheme, whose text is white, and the app puts nearly black under it. Nothing is added to the page: a background on its root would keep that of its body from filling the view.
- **Clear** hides what is there in this window. The page keeps its messages, as the session may still read them with `browser_logs`.
- The quote is a `pr_context` attachment, whose text every daemon passes on, so the change needs no new daemon.

## Alternatives considered

- **Poll the page while the console is open**: simpler in the page, but the error count would be unknown while it is closed, which is when it helps.
- **Send the messages themselves with each change**: a page that logs a lot would keep the app busy for a console nobody has open.

## Consequences

- A page in a frame has a console of its own, which is not shown.
- A page in the dark scheme stands on white until its first message, about 300 ms after it starts.
- The HTML preview of the editor runs no scripts, so it always has the white canvas. A file that asks for the dark scheme and sets no background has white text on it.
- Failed requests are not in the console unless the page reports them, as the web view does not tell.

## Verification

`browser_console_test.go` in `internal/state` covers the count, a new page, clearing and the quote, and the one in `internal/ui/workspace` the order of lines. `TestAPageIsDrawnOnTheCanvasOfItsScheme` covers both canvases. `TestKajiBrowserConsole` opens a page with an error; its messages appear only in a real web view.
