# Agent Note: A merge to main is released without tests

Status: implemented

## Problem

A release that waits for tests also waits for the machines that run them. Kaji merges to main many times a day, and its tests took runners and time from every merge and every release. #413 stopped releases from waiting for CI, and since #417 and #423 no pull request or merge starts it. One test was left: the release job ran `go test ./packages/daemon/backendrelease` before it built anything, so a failure there still kept a release back.

## Decision

A merge to main is released, and no test decides whether it is. `.github/workflows/release-on-main.yml` tags the newest commit and starts `.github/workflows/backend-release.yml`, which must not run `go test` or wait for another workflow's result.

`.github/workflows/ci.yml` holds the tests, among them those of `packages/daemon/backendrelease`. It starts only by hand: `gh workflow run ci.yml --ref <branch>`. Authors run the tests of what they change before they merge.

What still stops a release are checks of the release itself: the secrets are set, the version is new and is raised when `MinProtocolVersion` is, the macOS signature and notarization are valid, the command reports its version, and the update manifest is signed. An installed app or daemon could not update to a release that fails one of these, or older ones would be cut off by it.

## Alternatives considered

- **Keep the test of `packages/daemon/backendrelease` in the release job**: that package reads the update manifest, so a bug in it can keep daemons from updating, and the test is small. It is still a test that can hold a release back, and the manifest itself is checked after it is signed.
- **Run CI beside the release and only report its result**: it would show a broken main without delaying anything. It takes the same runners for every merge, which is the load that had to go.

## Consequences

- A release waits only for a runner, its own build and Apple's notarization.
- A broken merge reaches users, including daemons that update themselves. The fix is the next merge; a standalone daemon goes back to its previous version when a new one does not come up.
- Nobody is told that main fails its tests until somebody runs them.

## Verification

`backend-release.yml` and `release-on-main.yml` contain no `go test`, no `workflow_run` trigger and no job that needs one of another workflow.
