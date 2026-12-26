# Agent Note: The star chart is quiet behind text

Status: implemented

## Problem

The rings and diamonds of the star chart crossed the names in the sidebar, the entries of the file list and the lines of a conversation. A keyboard focus in the sidebar drew a ring around the whole list, which the scrolling cut off to a bright line at the bottom, beside the outline of the row the keys act on.

## Decision

- `motion.QuietSky` draws the glow and the small stars alone, and stands behind these three. Places that are looked at rather than read, such as portraits and equipment, keep the full chart.
- The list's own ring shows only while no row carries the outline, that is in an empty list, and it is drawn inside the list, where nothing cuts it off.

## Alternatives considered

- **Fainter rings**: they still cross letters, and at a strength that no longer disturbs they are not seen.

## Consequences

- A new surface with text takes `QuietSky`.

## Verification

`TestQuietSkyIsStarsAlone`, and pictures of a workspace in light, dark and zinc before and after.
