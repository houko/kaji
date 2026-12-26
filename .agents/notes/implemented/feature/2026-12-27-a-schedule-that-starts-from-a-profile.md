# Agent Note: A schedule that starts from a profile

Status: implemented

## Problem

The sessions a schedule starts had a provider, a model, a mode and a thinking level, but none of the instructions and MCP servers a session profile holds. A nightly triage that needs the issue tracker's server had to be started by hand.

## Decision

`Schedule.ProfileID` names the profile each run's session starts from. The form has a Profile field, `kaji schedule create` and `update` have `--profile`, and `create_schedule` has `profile`.

- **The profile is read at each run**, so an edit of it reaches the next run, unlike a session, which keeps what it started with.
- **It takes the place of provider, model, mode and thinking level.** The form hides those once a profile is chosen. A command may still set one of them beside it, which then wins, as for a new session.
- **A deleted profile fails the run** with that reason instead of starting the session without its instructions.
- **Only new sessions**: a schedule that prompts an existing session leaves its setup alone.
- **An outside client's mode ceiling holds**: when it creates or edits a schedule, the mode of the profile is limited and saved with the schedule.

## Alternatives considered

- **A list of MCP servers per schedule**: a profile already holds servers, and the instructions for using them belong beside them.
- **Copying the profile into the schedule**: two places to edit the same instructions.

## Consequences

- An app that does not know profiles shows such a schedule without a provider. Its edits keep the profile, since whoever clears a profile gives a provider in the same request.

## Verification

`packages/daemon/schedule` tests a run from a profile, a deleted one and a session that exists, `TestCLIScheduleChecksWhatItRuns` the commands and `TestKajiAcceptAutomations` the form.
