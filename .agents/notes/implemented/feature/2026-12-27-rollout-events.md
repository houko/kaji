# Agent Note: The control center says when a merge is live on every host

Status: implemented

## Problem

The [control center](2026-12-26-control-center.md) reported a merge and then nothing. To learn whether it was live, a manager had to poll `kaji rollout status` on the computer that runs the rollout, and that knows only its own nodes and only what it did itself. On 2026-12-26 a host got four versions from `kaji rollout` and two by updating itself, within two hours. One of these, 0.2.0.200, was tagged on the commit of 0.2.0.187 and took 21 commits away from a host that ran 0.2.0.190. No number said so.

## Decision

The events `rollout.build_started`, `rollout.build_failed`, `rollout.host_rolled`, `rollout.host_failed`, `rollout.waiting`, `rollout.done`, `rollout.failed` and `release.published` go into the stream of the control center and of the event webhook. Each carries the pull requests and all hosts with their state.

- **`kaji rollout` writes events to a file, not to the daemon.** It is a process of its own, and the first daemon it replaces is the one it would report to. `packages/daemon/rolloutlog` keeps the last 200 in the Kaji home (`rollout-log.json`). The daemon publishes what is new, and how far it got is on disk.
- **The answer to `control.watch` has the whole file.** The log of a link starts anew with each daemon, so an event between the start of a daemon and the return of the link would be lost. The center remembers the time of the last event it took from each daemon and passes over the rest.
- **The center also looks for itself.** It compares the version of each connected host with the one last reported. After a minute with another version it reports the host. By then a rollout has done so, with more to say, or the host went back. This covers automatic updates, the desktop app and `kaji daemon swap`.
- **GitHub says what a version has.** A host is `live` when its version is the one in question or its commit contains it, by GitHub's comparison of commits, which is kept because commits do not change. Without an answer the host is `unknown`, never `live`.
- **Pull requests are counted from the last commit that reached every node.** What a rollout that failed or was overtaken should have brought is in the next one again. They are read from the subjects of merge and squash commits.
- **A failed update is reported by the updater**, once for each release, because a daemon that never changed its version shows nothing to the center.
- **A release nobody reported** is found by the redirect of the releases page, which has no hourly limit, once a minute.
- **What the center knows is on disk** (`control-rollouts.json`), written before an event is sent: the center is replaced by the same rollout.

## Alternatives considered

- **A request with which the rollout reports to its daemon**: no file. The rollout would need a queue for the time without a daemon, and `kaji rollout now` would have to wait for it before it ends.
- **The daemon reads `state.json` of the rollout**: [webhook events survive restarts](../bug-fix/2026-12-26-webhook-events-survive-restarts.md) did that for `rollout.done` and `rollout.failed`, and it needs no new rollout process. It has the last state only, so a build that starts and fails between two looks is missed, and `--dir` can put it elsewhere. Keeping it beside the log would report each end twice.
- **Only what the center sees**: one mechanism for every way to update. It sees no builds, no reasons and no nodes that are not its hosts.
- **Compare version numbers**: needs no GitHub. The case above shows that it is wrong.
- **Watch the runs of the release workflow**: would report its builds as well. Releases come from `kaji rollout` now, and the workflow was last started by hand the day before.

## Consequences

- A watch that runs has to be restarted with this version before it reports. Until then its end is not reported either; the center still sees which version each host runs.
- `rollout.done` and `rollout.failed` keep the fields they had: `error`, `finishedAt` and `nodes`. A build that breaks is `rollout.build_failed` now, not `rollout.failed`.
- The computer that runs `kaji rollout` has to be the center or one of its hosts.
- A development build is only comparable when a rollout told its commit.
- A `control_center.events` that lists events does not get these until they are added.
- A webhook that is out of reach for longer than the retries still loses events; `digest.rollout` and `kaji control status` have the state.

## Verification

`events_test.go` in `packages/daemon/rollout` covers in fake time a host that is away, a lost answer, a host that goes back, a broken build, an upload that is tried again and what each brings. `control_rollouts_test.go` in `packages/daemon/server` moves the clock by hand over hosts that update themselves, go back and get an older commit under a higher number, and runs a center with a host whose daemon is replaced between two events. `TestUpdaterReportsAReleaseThatDidNotStay` covers the updater. None of them rolls a real release out.
