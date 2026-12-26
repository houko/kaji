# Agent Note: Placement has a host clone the project it lacks

Status: implemented

## Problem

Automatic placement and swarms passed over every connected host without a checkout of the project. A new host took no work until someone ran `kaji project sync` for each project, and an idle computer stayed idle meanwhile.

## Decision

- **A host that would get the work but lacks the project imports it first**, then is asked for a reservation again. `placeKeyed` does this for `--on auto`, and `makeWorkspace` for the workers of a swarm.
- **It is the import that `kaji project sync` uses** (`importProjectOn`), as in [the GitHub import](2026-12-26-daemon-imports-projects-from-github.md): the host chooses the folder and uses its own access. Neither a token nor a login in the address goes there. Requests that arrive together share one clone.
- **Everything that can rule the host out without the project is asked first**: labels, taints, caps and the provider. Nothing is cloned when the base commit is not on origin, since a clone would lack it too.
- **A failed clone rules the host out for this work only.** The next host gets it, and when none is left, the error says why the clone failed. When another host takes the work, [the line about the decision](../bug-fix/2026-12-26-placement-counts-the-load-now.md) says it.
- **The daemon that places the work asks for the clone, not the host inside its reservation.** A reservation is answered within 45 seconds, and hosts of earlier versions can already import.
- Clients wait `PlacedWorktreeTimeout`, which adds the time of a clone. The 30 seconds that work waits for room do not run during a clone.

This replaces the choice in the import note to leave placement alone. The reasons against it were a start of unknown length and code on a host that the user did not choose for it. The user who connects a host and does not switch placement off has chosen it for automatic work, and a host that silently takes none was the more common surprise.

## Alternatives considered

- **Prefer hosts that have the project and clone only when they are full**: no work waits for a clone while another host has room. The host the user works on always has the project, so new hosts would stay without work until it is full.
- **Start here and clone in the background for the next task**: no wait at all. The first task lands on the busy host, and a clone can turn out to be for nothing.
- **A switch for cloning**: careful users could keep the old behavior. `placement.disabled` and taints already keep automatic work, and with it the clone, off a host.

## Consequences

- The first task on a new host starts later, by the length of the clone, and up to 30 minutes for a very large repository.
- A round of a swarm waits for its clones, and its limit of 15 minutes covers them.
- A host that cannot reach the repository is asked again for each new task.
- Moving a session still needs the project on the other host.

## Verification

`placement_test.go` in `packages/daemon/server` places three tasks at once on a host without the project, and covers unpushed commits and a clone that fails. `swarm_test.go` does the same for workers, and `projectimport_test.go` covers a private repository that the host cannot read. All of them use daemons on one computer.
