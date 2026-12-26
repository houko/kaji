# Agent Note: Every turn is recorded in a usage history

Status: implemented

## Problem

A session keeps only the token counts of its last turn. The usage page added those up and called them totals, and nothing could say what a day, a model or a project had used. Deleting a session took its numbers along.

## Decision

The daemon writes one row to `usage_records` when a turn or a compaction settles: tokens as `protocol.SessionUsage` defines them, the turn's own cost, and the provider, model and project. `usage.history` sums the rows over periods, `kaji usage history` and the Usage window's History tab show them, and the token totals of `usage.snapshot` come from them.

- **Keyed by turn**: a turn that settles twice counts once.
- **Stopped and failed turns count** with what they last reported, since the requests were made.
- **No reference to the session, workspace or project**: the rows outlive all three, so the project's name is stored with them.
- **The client sends where the periods begin**: only it knows its user's time zone and its changes to summer time, so the daemon never works out a day.

## Alternatives considered

- **Sum the timeline's `turnUsage`**: it goes away with the session, is read from JSON, and holds the counts from before the providers were corrected.
- **Fill the table from existing sessions**: their tokens are those counts, and their cost has no date. The history says since when it records instead.
- **Send a time zone name**: Go on iOS and Android cannot tell the name of the local zone.

## Consequences

- Cached input is a figure of its own and is left out of the bars and of "Tokens", since it would dwarf everything else at a tenth of the price or less.
- The token totals start at zero with the update. Recorded spend still comes from the sessions, as before.
- Agents that report no cost show none; Kaji does not estimate it from the tokens.
- Requests Kaji makes outside a turn, such as titles and commit messages, are not recorded.
- One row per turn is kept for good, about a hundred bytes.

## Verification

`TestTurnsAreRecordedInTheUsageHistory` covers a running cost counter, a stopped turn and a deleted session. `TestKajiUsageHistory` runs a turn and opens the tab. `TestUsageHistory` covers the edges of periods and a turn saved twice.
