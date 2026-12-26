# Agent Note: A daemon's PID and the header of a folder with repositories

Status: implemented

## Problem

Two faults were seen on pictures of the app.

- Settings > Daemon showed "PID 1.881694e+06". The status arrives as JSON in a `map[string]any`, where every number is a float64, and `fmt` prints one of a million or more with an exponent. PIDs of that size are ordinary on Linux. `kaji daemon status` printed the uptime in the same way after eleven and a half days.
- The header of a folder with several repositories showed "3 repositories" next to a dead Push button and "Not a git repository".

## Decision

- The PID and the uptime are printed as whole numbers.
- The header leaves out Push, its menu and its message while the folder has repositories and none is chosen, as it already leaves out the branch. They return with the chosen repository. The controls stay mounted, so the shortcut for the next step finds its button disabled instead of waiting for a later one.

## Alternatives considered

- **Decode the daemon's status into a struct**: it would rule the fault out for every number, but the map is what lets the app show fields of newer daemons, and only these two numbers can grow that large.
- **Unmount the controls**: a press of the shortcut would then wait and fire when a repository is chosen.

## Consequences

- A plain folder without any repository keeps its message, which says why there is no Push.

## Verification

`TestDaemonPIDIsAWholeNumber` prints PIDs from the JSON of a status. `TestKajiFolderRepositories` checks that the header offers no Push.
