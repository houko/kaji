# Agent Note: Conversations show days and times

Status: implemented

## Problem

A session lives for days, but its conversation on a computer said nowhere when something was said: a sent message tells its time while the pointer is on it, and a reply told none at all. On a phone a line with the time stands after each pause.

## Decision

- **A line with the day stands where another day begins** (`chatview.DayBreaks`), by name for today and yesterday, otherwise with weekday and date. A conversation of one day has none, and neither has the first entry on screen, as older ones may still load above it.
- **The last reply of a turn tells when it came**, beside the time and the tokens the turn took: the time alone for today, the day with it otherwise.

## Alternatives considered

- **The time on every message**: the ones between the work of a turn say the same minute again and again.
- **The phone's line after each pause**: on a computer a sent message tells its time already, and a line for every lunch break stands in the way of reading.

## Consequences

- A turn that runs over midnight has the line at its first entry of the new day.
- Phones keep their lines after pauses, which name the day too.
