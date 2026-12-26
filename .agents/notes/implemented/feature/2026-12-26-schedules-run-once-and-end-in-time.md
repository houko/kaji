# Agent Note: A schedule can run once at a set time, and a run can have a time limit

Status: implemented

## Problem

A schedule had a cron expression, an interval or a trigger. "Tomorrow at nine, check that the release is out" took a cron expression for one day of the year with a limit of one run, which few people write and which fires again next year when the limit is forgotten. And a run ended only when its turn did or when the turn made no progress. A run that waits for an answer nobody gives, or one that keeps itself busy, held one of the run slots all night.

## Decision

- **`Schedule.At` is a third cadence**, next to the cron expression and the interval. It excludes both and the triggers.
- **The run at that time completes the schedule, whatever comes of it**, also when the pre-run check skips it. A run by hand before that does not use it up. Another time, or a cadence, arms the schedule again.
- **A time that passed while the daemon was off or the computer slept is made up for** within half a minute, as `at` does on Unix. A cron schedule may skip a round because the next one comes, but here nothing else would come.
- **What may have happened is not repeated.** A one-time run that the end of the daemon cut short completes its schedule, with the run marked as interrupted. A schedule whose time passed while it was paused is not resumed without a new time.
- **`TimeLimitMinutes` counts the whole run**, with the pre-run check, the wait for an answer and the wait for a usage limit, because all of them hold the slot. The run fails with the limit as the reason, and its session stays, since its work is not done. A run that outlives a restart of the daemon keeps the time it used.
- **People write times as they say them**: `09:00` is the next nine o'clock, `2h` is from now, and a date with a time is read in the zone of the computer the command runs on. The app has a date picker.

## Alternatives considered

- **A cron expression with a run limit of one behind a friendlier form**: the daemon would show it as a yearly schedule, and a run missed during sleep or a restart would be a year away.
- **The daemon-wide limit on the time of a turn**: it applies to every session, counts only work and lets the user continue. A nightly check needs its own limit and an end.

## Consequences

- An older app shows a one-time schedule as one without a cadence and cannot save it, because the daemon refuses a schedule without one. Pausing and deleting it work.
- An older daemon would drop both fields, so the app does not offer them there and the command says that the daemon is too old.

## Verification

`TestParseRunTime` and `TestParseTimeLimit` cover how times are read, the tests of `once_test.go` in the package `schedule` the single run, missed and interrupted runs, what is refused and the limit, `schedule_once_test.go` in `apps/cli` the command, and `TestKajiSchedulesAndScriptsVisual` the form.
