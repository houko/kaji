# Agent Note: The status page of a daemon shows load over time and explains placement

Status: implemented

## Problem

`/status` was one inline HTML file with the current numbers of each host. It could not show whether a host is busy for a moment or for half an hour, and named a reason such as `cpu` without the reading and the limit behind it. Data, drawing and controls were in one script without tests, and inline code kept the content security policy loose.

## Decision

The page is a live dashboard of the daemon and its connected hosts: totals, one card per host with charts of CPU, memory and running sessions, the placement state with its numbers, and the daemons behind each load balancer.

- **Files**: `packages/daemon/server/fleetui` holds ES modules that the daemon embeds and serves at `/status/{file}`. The page needs no build step and no dependency. The policy allows styles and scripts from the daemon only, never inline ones.
- **Contract**: `model.js` turns `/status.json` into what is shown and is pure, so Node tests it without a browser. `view.js` and `charts.js` draw it and update the page in place, which keeps focus, hover and open lists. `app.js` and `controls.js` ask for data and handle filters, order, search, pause, sign-in, language and appearance. Text from a host must reach the page as text, never as markup.
- **Sign-in**: the page is also on the [port for the network](2026-12-26-control-pages-on-the-network.md) and follows its rules. `storage.js` keeps the token under the same keys as `page.js` of the control page, so one link opens both. A change to one must be made in the other.
- **History**: the placer keeps 180 samples per host, one for each 10 seconds, as `FleetNode.history`. It keeps the first successful reading of each step. A host that does not answer leaves a gap, and one that leaves the list loses its history. The history is in memory only and starts empty with the daemon.
- **Reasons**: `blockedBy` in `model.js` repeats the reopening rule of `placement/gauge.go`, so a host below its cap can say at which reading it takes tasks again. A change to one must be made in the other.
- **Attention**: a host counts as needing attention when it is out of reach, is held back by a limit or an outdated daemon, or failed to replace its daemon. One that is turned off, [tainted](2026-12-26-swarms-are-scheduled-like-a-cluster.md) or restarting does not: somebody chose that, or it ends by itself. A tainted host names its taints.
- **Low caps**: a CPU or memory cap reopens at 10 points below it or at half of it, whichever is higher. With a cap of 10 or less, 10 points below was a reading that never came, so the host stayed closed.
- **One collection at a time**: requests that arrive during a collection share its result through `singleflight`, so one slow host does not queue up the readers.

## Alternatives considered

- **Sample only while the page is open**: a daemon nobody looks at does no extra work. The charts would then start empty exactly when somebody opens the page to see what happened.
- **Keep every reading, one each 3 seconds**: spikes would show better. It takes three times the memory and the traffic for charts about 120 pixels wide.
- **Put the history into the placer's `Status()`**: one call would return everything. Each placement of work asks for that status, and would copy samples it never reads.
- **Keep one inline file**: one request loads the page. It needs an exception in the policy for inline code, and nothing in it can be tested on its own.

## Consequences

- The charts are filled as soon as the page opens, for about 6 KB of memory per host. Connected hosts get no more requests than before.
- A daemon without connected hosts now measures itself every 10 seconds, which it did only on demand before.
- Cards in a row are equally tall and share their lines, so an open list of daemons leaves blank space in its neighbours.
- Hosts that cannot be read come after the others in every order.

## Verification

`make test-status-page` runs the Node tests of the model, the texts and the kept token, also in CI. `packages/daemon/placement` tests the history and the reopening of low caps, and `TestFleetPage*` in `packages/daemon/server` the files, the headers and the sign-in. `TestControlPagesListener` checks that the port for the network serves the files too. The layout has no automated test: it was checked in Chromium in light and dark, in three languages, at widths of 1440, 390 and 320.
