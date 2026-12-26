# Agent Note: Lists are read again on a slow connection

Status: implemented

## Problem

After it connects, the app reads the directory (projects and sessions), the workspaces and six smaller lists. All of them shared 15 seconds, and whatever did not arrive was skipped. On a slow link the app then said "connected" over old lists, and the messages that waited for the computer stayed where they were, because they go out only once the sessions and workspaces are known. Nothing read the lists again before the next connect. A waiting message whose answer took more than 30 seconds also stayed until then.

## Decision

- **The directory and the workspaces have 30 seconds each.** The other lists share 15 seconds, as before.
- **When one of the two runs out of time, the whole refresh is repeated** after 1 second, doubling up to 30, while the same connection holds (`retryRefresh` in `apps/kaji/internal/state/state.go`). One repeat waits for a connection, however many of the actions that refresh the lists failed.
- **Only a missing answer is a reason to repeat.** The daemon would refuse a request again, for example one that a device may not make.
- **`RefreshAllThen` runs its function after the first try.** A list that is pulled down must not show its spinner until the link gets better.
- **The outbox goes on by itself after 5 seconds** when an answer did not come in time and the connection still holds, for the shown computer and those in the background. The message keeps its ID, so the daemon takes it once, and those after it wait for it.

## Alternatives considered

- **Drop the connection and dial again**, as the session with a background computer does when its lists do not arrive: one mechanism for both. It would tear down terminals and subscriptions, and a new connection is no faster.
- **Repeat only the list that is missing**: less traffic. Three places would apply the lists instead of one, and the messages need both.

## Consequences

- A refresh on a link that brings nothing ends after up to 75 seconds instead of 15, unless the connection is given up first, which takes about 40.
- The smaller lists are read again only together with a repeat, or by the next refresh.

## Verification

`apps/kaji/internal/state/refresh_retry_test.go` loses requests and answers between the app and a daemon.
