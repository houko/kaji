# Agent Note: The status page of a daemon shows load over time and explains placement

Status: implemented

## Problem

`/status` was one inline HTML file with the current numbers of each host. It could not show whether a host is busy for a moment or for half an hour, and named a reason such as `cpu` without the reading and the limit behind it. Data, drawing and controls were in one script without tests, and inline code kept the content security policy loose.

## Decision

The page is a live dashboard of the daemon and its connected hosts: the free slots of now, one card per host that starts with how much fits, what limits it and what to do, then charts of CPU, memory and running sessions, and the daemons behind each load balancer.

- **Files**: `packages/daemon/server/fleetui` holds ES modules that the daemon embeds and serves at `/status/{file}`. The page needs no build step and no dependency. The policy allows styles and scripts from the daemon only, never inline ones.
- **Contract**: `model.js` turns `/status.json` into what is shown and is pure, so Node tests it without a browser. `view.js` and `charts.js` draw it and update the page in place, which keeps focus, hover and open lists. `app.js` and `controls.js` ask for data and handle filters, order, search, pause, sign-in, language and appearance. Text from a host must reach the page as text, never as markup.
- **Free slots**: a daemon [counts them itself](../bug-fix/2026-12-26-placement-counts-the-load-now.md) as `load.slots`, by which placement orders the hosts, and the page shows that number. Only for a daemon that predates it, `room` in `model.js` estimates how many more sessions fit now: the slots that the session limit leaves, or the session limit times the free share of the CPU or memory limit when that is less. The page then says "about" and names the limit. In the estimate a host that accepts tasks has at least one slot. One that takes none has none in either, so the total never counts a host that is full, off or out of reach.
- **Plain words first**: a host that is held back or out of reach says what is wrong and what to do, with the command where there is one. The error as the daemon reports it stays below, for whoever has to search for it. An active daemon that takes no tasks because of a problem is not shown as simply online.
- **Nothing old passes for now**: a host that runs without a load reading shows that the reading is missing and how old the last one is, never an empty card or the last numbers. A reading of the page older than 20 seconds, after a pause, a lost connection or a sleeping computer, shows its age and loses its colours. The control page does the same with a lost connection and with what an offline host last reported.
- **Pressure on the control page**: `control.json` names the resource that is short, its severity and since when. The processes behind it stay off the network, as before.
- **Sign-in**: the page is also on the [port for the network](2026-12-26-control-pages-on-the-network.md) and follows its rules. `storage.js` keeps the token under the same keys as `page.js` of the control page, so one link opens both. A change to one must be made in the other.
- **History**: the placer keeps 180 samples per host, one for each 10 seconds, as `FleetNode.history`. It keeps the first successful reading of each step. A host that does not answer leaves a gap, and one that leaves the list loses its history. The history is in memory only and starts empty with the daemon.
- **Reasons**: `blockedBy` in `model.js` tells a host that reached a cap from one below it that has no room for another session. For the disk it repeats the rule of `placement/gauge.go`; a change to one must be made in the other.
- **Attention**: a host counts as needing attention when it is out of reach, is held back by a limit or an outdated daemon, or failed to replace its daemon. One that is turned off, [tainted](2026-12-26-swarms-are-scheduled-like-a-cluster.md) or restarting does not: somebody chose that, or it ends by itself. A tainted host names its taints.
- **Low caps**: a CPU or memory cap reopens at 10 points below it or at half of it, whichever is higher. With a cap of 10 or less, 10 points below was a reading that never came, so the host stayed closed.
- **One collection at a time**: requests that arrive during a collection share its result through `singleflight`, so one slow host does not queue up the readers.

## Alternatives considered

- **Sample only while the page is open**: a daemon nobody looks at does no extra work. The charts would then start empty exactly when somebody opens the page to see what happened.
- **Keep every reading, one each 3 seconds**: spikes would show better. It takes three times the memory and the traffic for charts about 120 pixels wide.
- **Put the history into the placer's `Status()`**: one call would return everything. Each placement of work asks for that status, and would copy samples it never reads.
- **Keep one inline file**: one request loads the page. It needs an exception in the policy for inline code, and nothing in it can be tested on its own.

- **Show running sessions against the sum of all session limits**: exact and simple, and what the page showed first. It read as "36 of 114" while most of the 114 were on hosts that were full, off or out of memory.
- **Estimate from what each running session uses**: closer for a steady load. Sessions differ too much, other programs count as well, and an idle host has nothing to divide by.

## Consequences

- The charts are filled as soon as the page opens, for about 6 KB of memory per host. Connected hosts get no more requests than before.
- A daemon without connected hosts now measures itself every 10 seconds, which it did only on demand before.
- The free slots are a guess: a heavy session can use up what three light ones would have.
- Cards in a row are equally tall and share their lines, so an open list of daemons leaves blank space in its neighbours. The list opens by itself only during a replacement.
- Hosts that cannot be read come after the others in every order.

## Verification

`make test-status-page` runs the Node tests of the model, the texts and the kept token, also in CI. `packages/daemon/placement` tests the history and the reopening of low caps, and `TestFleetPage*` in `packages/daemon/server` the files, the headers and the sign-in. `TestControlPagesListener` checks that the port for the network serves the files too. The layout has no automated test: it was checked in Chromium in light and dark, in three languages, at widths of 1440, 390 and 320.
