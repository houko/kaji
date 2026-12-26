# Agent Note: Connections are checked after a wake

Status: implemented

## Problem

A connection can die without a sign while a computer sleeps or changes its network. The client asks for an answer every 10 seconds and gives up after 30 seconds of silence, so for up to 40 seconds the app showed a computer as connected that nothing reached. A computer that was already known to be away waited out its backoff, up to 15 seconds, or 30 for one in the background, although the network was back.

## Decision

- **Three signals start a check**: `desktop.SystemWakes`, `OnNetworkChange`, and the return from the background, because a phone suspends the app there and counts no wakes (`checkAfterWake` in `apps/kaji/internal/state/conn_lost.go`). Without a network the check waits for the signal that it is back.
- **A connected computer is probed, not dialed again.** `client.Probe` sends one ping and drops the connection when nothing arrives for 5 seconds. A connection that answers keeps its terminals and subscriptions.
- **A probe has its own clock.** The clock of `watchSilence` runs from the oldest unanswered ping and is meant for 30 seconds of silence. The probe asks only what arrived since it began. It keeps the allowance for what was sent ahead on a slow link, and does not count the time in which the read loop is busy.
- **Only an answer to the probe's ping, or to a later one, ends the probe.** Other data restarts the wait but does not end it, because after a wake the socket can still hold what arrived before the sleep.
- **Signals that follow each other share one probe**, and each starts the 5 seconds over, as a network often comes back in steps.
- **A computer that waits for its next try is dialed at once.** `retrySeq` tells that wait from a running dial, which goes on. A computer that only the user can bring back is left alone.
- **This computer's own daemon, routes through another computer and browsers are not probed**: the first needs no network, a route depends on a connection that is probed itself, and a browser does not show a large frame arriving.

## Alternatives considered

- **Shorten the 30 seconds for everyone**: no new signal. Slow links would then lose living connections in everyday use.
- **Dial again at every signal**: simpler, and certain. Each wake would tear down living connections, with their terminals and unsent requests, also when only the Wi-Fi changed next to a cable.

## Consequences

- A computer that answers a wake more slowly than 5 seconds is dialed again although its connection would have lived.
- A dial that runs when the signal comes is left to its limit of 10 seconds.
- Where the system does not report network changes, only wakes and the return to the app count.

## Verification

`TestDeadConnectionsAreReplacedAfterWake` and `TestWakeSkipsTheWaitForTheNextTry` cover the app with a shown and a background computer, `TestRefusedHostIsDialedAgainOnlyForTheUser` the host that needs the user, and the `TestProbe` tests in `packages/client` the probe.
